# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183
# what distro is the image being built for
ARG ALPINE_TAG=3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
ARG DEBIAN_TAG=13.8-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
# renovate: datasource=docker depName=golang versioning=docker
ARG GOLANG_TAG=1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280

# renovate: datasource=github-releases depName=open-policy-agent/conftest
ARG DEFAULT_CONFTEST_VERSION=0.71.1

# Stage 1: build artifact and download deps

FROM --platform=$BUILDPLATFORM golang:${GOLANG_TAG} AS builder

# These are automatically populated by Docker
ARG TARGETOS
ARG TARGETARCH

ARG ATLANTIS_VERSION=dev
ENV ATLANTIS_VERSION=${ATLANTIS_VERSION}
ARG ATLANTIS_COMMIT=none
ENV ATLANTIS_COMMIT=${ATLANTIS_COMMIT}
ARG ATLANTIS_DATE=unknown
ENV ATLANTIS_DATE=${ATLANTIS_DATE}

ARG DEFAULT_CONFTEST_VERSION
ENV DEFAULT_CONFTEST_VERSION=${DEFAULT_CONFTEST_VERSION}

WORKDIR /app

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . /app
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -mod=readonly -trimpath -ldflags "-s -w -X 'main.version=${ATLANTIS_VERSION}' -X 'main.commit=${ATLANTIS_COMMIT}' -X 'main.date=${ATLANTIS_DATE}'" -v -o atlantis .

# Conftest publishes no Linux ARM32 archive. Build the same release on the
# native builder using the Go checksum database and upstream version flags.
FROM --platform=$BUILDPLATFORM golang:${GOLANG_TAG} AS arm-conftest
ARG TARGETPLATFORM
ARG DEFAULT_CONFTEST_VERSION
RUN mkdir /out && if [ "$TARGETPLATFORM" = linux/arm/v7 ]; then \
    module="github.com/open-policy-agent/conftest@v${DEFAULT_CONFTEST_VERSION}" && \
    go mod download "$module" && cd "$(go env GOMODCACHE)/$module" && \
    CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -mod=readonly -trimpath \
      -ldflags "-s -w -X github.com/open-policy-agent/conftest/internal/version.Version=${DEFAULT_CONFTEST_VERSION}" \
      -o /out/conftest ./main.go; fi

FROM debian:${DEBIAN_TAG} AS debian-base

# Define package versions for Debian
# renovate: datasource=deb depName=ca-certificates
ENV DEBIAN_CA_CERTIFICATES_VERSION="20250419+deb13u1"
# renovate: datasource=deb depName=curl
ENV DEBIAN_CURL_VERSION="8.14.1-2+deb13u7"
# renovate: datasource=deb depName=git
ENV DEBIAN_GIT_VERSION="1:2.47.3-0+deb13u1"
# renovate: datasource=deb depName=unzip
ENV DEBIAN_UNZIP_VERSION="6.0-29+deb13u1"
# renovate: datasource=deb depName=openssh-client
ENV DEBIAN_OPENSSH_CLIENT_VERSION="1:10.0p1-7+deb13u4"
# Keep ps and pgrep available to custom workflows after dropping openssh-server.
# renovate: datasource=deb depName=procps
ENV DEBIAN_PROCPS_VERSION="2:4.0.4-9"
# renovate: datasource=deb depName=dumb-init
ENV DEBIAN_DUMB_INIT_VERSION="1.2.5-3"
# renovate: datasource=deb depName=gnupg
ENV DEBIAN_GNUPG_VERSION="2.4.7-21+deb13u1"
# renovate: datasource=deb depName=openssl
ENV DEBIAN_OPENSSL_VERSION="3.5.10-1~deb13u1"

# Set up the 'atlantis' user and adjust permissions. User with uid 1000 is for backwards compatibility
RUN groupadd --gid 1000 atlantis && \
    useradd --uid 100 --system --create-home --gid 1000 --shell /bin/bash atlantis && \
    useradd --uid 1000 --system --home=/home/atlantis --gid 1000 --shell /bin/bash atlantis2 && \
    chown atlantis:atlantis /home/atlantis/ && \
    chmod ug+rwx /home/atlantis/

# Install packages needed to run Atlantis.
# We place this last as it will bust less docker layer caches when packages update
RUN apt-get update && \
    apt-get install -y --no-install-recommends \
    ca-certificates=${DEBIAN_CA_CERTIFICATES_VERSION} \
    curl=${DEBIAN_CURL_VERSION} \
    git=${DEBIAN_GIT_VERSION} \
    unzip=${DEBIAN_UNZIP_VERSION} \
    openssh-client=${DEBIAN_OPENSSH_CLIENT_VERSION} \
    procps=${DEBIAN_PROCPS_VERSION} \
    dumb-init=${DEBIAN_DUMB_INIT_VERSION} \
    gnupg=${DEBIAN_GNUPG_VERSION} \
    openssl=${DEBIAN_OPENSSL_VERSION} && \
    apt-get clean && \
    rm -rf /var/lib/apt/lists/*

FROM debian-base AS deps

# Get the architecture the image is being built for
ARG TARGETPLATFORM
WORKDIR /tmp/build

# install conftest
ARG DEFAULT_CONFTEST_VERSION
ENV DEFAULT_CONFTEST_VERSION=${DEFAULT_CONFTEST_VERSION}
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
COPY --from=arm-conftest /out/ /usr/local/bin/
RUN AVAILABLE_CONFTEST_VERSIONS=${DEFAULT_CONFTEST_VERSION} && \
    case ${TARGETPLATFORM} in \
        "linux/amd64") CONFTEST_ARCH=x86_64 ;; \
        "linux/arm64") CONFTEST_ARCH=arm64 ;; \
        "linux/arm/v7") exit 0 ;; \
        *) echo "unsupported target platform: ${TARGETPLATFORM}" >&2; exit 1 ;; \
    esac && \
    for VERSION in ${AVAILABLE_CONFTEST_VERSIONS}; do \
        curl -LOs "https://github.com/open-policy-agent/conftest/releases/download/v${VERSION}/conftest_${VERSION}_Linux_${CONFTEST_ARCH}.tar.gz" && \
        curl -LOs "https://github.com/open-policy-agent/conftest/releases/download/v${VERSION}/checksums.txt" && \
        awk -v archive="conftest_${VERSION}_Linux_${CONFTEST_ARCH}.tar.gz" '$2 == archive' checksums.txt | sha256sum -c && \
        mkdir -p "/usr/local/bin/cft/versions/${VERSION}" && \
        tar -C "/usr/local/bin/cft/versions/${VERSION}" -xzf "conftest_${VERSION}_Linux_${CONFTEST_ARCH}.tar.gz" && \
        ln -s "/usr/local/bin/cft/versions/${VERSION}/conftest" /usr/local/bin/conftest && \
        rm "conftest_${VERSION}_Linux_${CONFTEST_ARCH}.tar.gz" && \
        rm checksums.txt; \
    done

# install git-lfs
# renovate: datasource=github-releases depName=git-lfs/git-lfs
ENV GIT_LFS_VERSION=3.8.1

# Keep these hashes in sync with GIT_LFS_VERSION; mismatches fail closed.
# SHA256 hashes are published in the release's signed sha256sums.asc file.
RUN case ${TARGETPLATFORM} in \
        "linux/amd64") GIT_LFS_ARCH=amd64; GIT_LFS_SHA256=e72cf723a4a660438862282e8aecf3885fc8123e88bfcad534cf6b941a354b75 ;; \
        "linux/arm64") GIT_LFS_ARCH=arm64; GIT_LFS_SHA256=67895dd77b63329796bc5efdd47b57f218e1f7b98717ebaf936a8238dbcaec0f ;; \
        "linux/arm/v7") GIT_LFS_ARCH=arm; GIT_LFS_SHA256=51850fba78f08c8ffe86e162ce277a36fb41929ba699c2853f4b0ff178cf0eb2 ;; \
        *) echo "unsupported target platform: ${TARGETPLATFORM}" >&2; exit 1 ;; \
    esac && \
    curl -L -s --output git-lfs.tar.gz "https://github.com/git-lfs/git-lfs/releases/download/v${GIT_LFS_VERSION}/git-lfs-linux-${GIT_LFS_ARCH}-v${GIT_LFS_VERSION}.tar.gz" && \
    echo "${GIT_LFS_SHA256}  git-lfs.tar.gz" | sha256sum -c - && \
    tar --strip-components=1 -xf git-lfs.tar.gz && \
    chmod +x git-lfs && \
    mv git-lfs /usr/bin/git-lfs && \
    git-lfs --version

# Stage 2 - Alpine
# Creating the individual distro builds using targets.
#
# Since v0.49.0 the images ship no Terraform or OpenTofu binaries. Atlantis
# downloads the version it needs at runtime (see --default-tf-version and
# --tf-download), so the image carries none of the advisories filed against
# bundled third-party binaries.
#
# With no terraform on PATH, Atlantis refuses to start until
# --default-tf-version is set (flag, ATLANTIS_DEFAULT_TF_VERSION, or the
# server config file). Deliberately no ENV ATLANTIS_DEFAULT_TF_VERSION here:
# environment variables take precedence over the server config file, so a
# version baked into the image would silently override a version pinned in
# that file.
FROM alpine:${ALPINE_TAG} AS alpine

ARG ATLANTIS_PORT=4141

EXPOSE ${ATLANTIS_PORT}

HEALTHCHECK --interval=5m --timeout=3s \
    CMD curl -f http://localhost:${ATLANTIS_PORT:-4141}/healthz || exit 1

# Set up the 'atlantis' user and adjust permissions
RUN addgroup --gid 1000 atlantis && \
    adduser -u 100 -S -G atlantis atlantis && \
    chown atlantis:root /home/atlantis/ && \
    chmod u+rwx /home/atlantis/

# copy atlantis binary
COPY --from=builder /app/atlantis /usr/local/bin/atlantis
# copy dependencies
COPY --from=deps /usr/local/bin/conftest /usr/local/bin/conftest
COPY --from=deps /usr/bin/git-lfs /usr/bin/git-lfs
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh

# renovate: datasource=apk depName=ca-certificates
ENV CA_CERTIFICATES_VERSION="20261020-r0"
# renovate: datasource=apk depName=curl
ENV CURL_VERSION="8.23.0-r0"
# renovate: datasource=apk depName=git
ENV GIT_VERSION="2.54.1-r0"
# renovate: datasource=apk depName=unzip
ENV UNZIP_VERSION="6.0-r16"
# renovate: datasource=apk depName=bash
ENV BASH_VERSION="5.3.9-r1"
# renovate: datasource=apk depName=openssh-client-default
ENV OPENSSH_CLIENT_VERSION="10.3_p1-r2"
# renovate: datasource=apk depName=dumb-init
ENV DUMB_INIT_VERSION="1.2.5-r4"
# renovate: datasource=apk depName=gcompat
ENV GCOMPAT_VERSION="1.1.0-r4"
# renovate: datasource=apk depName=coreutils-env
ENV COREUTILS_ENV_VERSION="9.11-r0"

# Install packages needed to run Atlantis.
# We place this last as it will bust less docker layer caches when packages update
RUN apk add --no-cache \
    ca-certificates=${CA_CERTIFICATES_VERSION} \
    curl=${CURL_VERSION} \
    git=${GIT_VERSION} \
    unzip=${UNZIP_VERSION} \
    bash=${BASH_VERSION} \
    openssh-client-default=${OPENSSH_CLIENT_VERSION} \
    dumb-init=${DUMB_INIT_VERSION} \
    gcompat=${GCOMPAT_VERSION} \
    coreutils-env=${COREUTILS_ENV_VERSION}

# Strip file capabilities only under fcap_scan_dirs (common rootfs locations for
# binaries and libs: /bin, /sbin, /usr, /opt, /lib, /lib64). This is a scoped
# scan, not a full getcap -r /: walking from / would traverse /proc, /sys, /dev,
# etc. and is slow/noisy. Anything outside fcap_scan_dirs is not checked. Strip
# and verify share the same list; post-pass getcap|grep fails the build if
# capabilities remain under that scope.
# renovate: datasource=apk depName=libcap
ENV LIBCAP_VERSION="2.78-r0"
# hadolint ignore=DL4006
RUN fcap_scan_dirs="/bin /sbin /usr /opt /lib /lib64" && \
    apk add --no-cache libcap=${LIBCAP_VERSION} && \
    command -v getcap >/dev/null && command -v setcap >/dev/null && \
    for d in $fcap_scan_dirs; do \
        [ -d "$d" ] && getcap -r "$d" 2>/dev/null; \
    done | awk '{ print $1 }' | sort -u | while read -r f; do \
        [ -n "$f" ] && { setcap -r "$f" 2>/dev/null || echo "warning: could not strip caps from $f" >&2; }; \
    done && \
    remaining="$(for d in $fcap_scan_dirs; do [ -d "$d" ] && getcap -r "$d" 2>/dev/null || :; done)" && \
    if [ -n "$remaining" ]; then \
        echo "failed to remove all file capabilities (post-pass getcap under fcap_scan_dirs):" >&2; \
        echo "$remaining" >&2; \
        exit 1; \
    fi && \
    apk del --no-cache libcap

ARG DEFAULT_CONFTEST_VERSION
ENV DEFAULT_CONFTEST_VERSION=${DEFAULT_CONFTEST_VERSION}
RUN ln -s conftest "/usr/local/bin/conftest${DEFAULT_CONFTEST_VERSION}"

# Set the entry point to the atlantis user and run the atlantis command
USER atlantis
ENTRYPOINT ["docker-entrypoint.sh"]
CMD ["server"]

# Stage 2 - Debian
FROM debian-base AS debian

ARG ATLANTIS_PORT=4141

EXPOSE ${ATLANTIS_PORT}

HEALTHCHECK --interval=5m --timeout=3s \
    CMD curl -f http://localhost:${ATLANTIS_PORT:-4141}/healthz || exit 1

# copy atlantis binary
COPY --from=builder /app/atlantis /usr/local/bin/atlantis
# copy dependencies
COPY --from=deps /usr/local/bin/conftest /usr/local/bin/conftest
COPY --from=deps /usr/bin/git-lfs /usr/bin/git-lfs
# copy docker-entrypoint.sh
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh

ARG DEFAULT_CONFTEST_VERSION
ENV DEFAULT_CONFTEST_VERSION=${DEFAULT_CONFTEST_VERSION}
RUN ln -s conftest "/usr/local/bin/conftest${DEFAULT_CONFTEST_VERSION}"

# Same as Alpine: strip and verify only under fcap_scan_dirs (scoped rootfs
# trees, not the entire image). Post-pass: if getcap still reports any
# "path = cap_set" line under that scope, the build fails. Strip may use
# 2>/dev/null and setcap || true; verification is the hard guarantee.
# renovate: datasource=deb depName=libcap2-bin
ENV DEBIAN_LIBCAP2_BIN_VERSION="1:2.75-10+deb13u1+b3"
# hadolint ignore=DL4006
RUN fcap_scan_dirs="/bin /sbin /usr /opt /lib /lib64" && \
    apt-get update && \
    apt-get install -y --no-install-recommends libcap2-bin=${DEBIAN_LIBCAP2_BIN_VERSION} && \
    command -v getcap >/dev/null && command -v setcap >/dev/null && \
    for d in $fcap_scan_dirs; do \
        [ -d "$d" ] && getcap -r "$d" 2>/dev/null; \
    done | awk '{ print $1 }' | sort -u | while read -r f; do \
        [ -n "$f" ] && { setcap -r "$f" 2>/dev/null || echo "warning: could not strip caps from $f" >&2; }; \
    done && \
    remaining="$(for d in $fcap_scan_dirs; do [ -d "$d" ] && getcap -r "$d" 2>/dev/null || :; done)" && \
    if [ -n "$remaining" ]; then \
        echo "failed to remove all file capabilities (post-pass getcap under fcap_scan_dirs):" >&2; \
        echo "$remaining" >&2; \
        exit 1; \
    fi && \
    apt-get purge -y libcap2-bin && \
    apt-get autoremove -y && \
    apt-get clean && \
    rm -rf /var/lib/apt/lists/*

# Set the entry point to the atlantis user and run the atlantis command
USER atlantis
ENTRYPOINT ["docker-entrypoint.sh"]
CMD ["server"]
