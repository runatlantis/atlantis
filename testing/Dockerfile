# renovate: datasource=docker depName=golang versioning=docker
ARG GOLANG_TAG=1.27.4@sha256:6c84d962396dfb090cedb41e7ec9e9f979888641bb159a317a2bcb11c4f99bd5
# renovate: datasource=github-releases depName=open-policy-agent/conftest
ARG CONFTEST_VERSION=0.71.1

# Upstream has no ARM32 release. Use the native builder and the Go checksum
# database, not an ARM64 archive that happens to run under binfmt.
FROM --platform=$BUILDPLATFORM golang:${GOLANG_TAG} AS arm-conftest
ARG TARGETPLATFORM
ARG CONFTEST_VERSION
RUN mkdir /out && if [ "$TARGETPLATFORM" = linux/arm/v7 ]; then \
    module="github.com/open-policy-agent/conftest@v${CONFTEST_VERSION}" && \
    go mod download "$module" && cd "$(go env GOMODCACHE)/$module" && \
    CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -mod=readonly -trimpath \
      -ldflags "-s -w -X github.com/open-policy-agent/conftest/internal/version.Version=${CONFTEST_VERSION}" \
      -o /out/conftest ./main.go; fi

FROM golang:${GOLANG_TAG}

RUN apt-get update && apt-get --no-install-recommends -y install unzip \
    && apt-get clean \
    && rm -rf /var/lib/apt/lists/*

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# Install Terraform
# renovate: datasource=github-releases depName=hashicorp/terraform versioning=hashicorp
ENV TERRAFORM_VERSION=1.16.6
ARG TARGETPLATFORM
RUN case "$TARGETPLATFORM" in \
        linux/amd64) ARCH=amd64 ;; \
        linux/arm64|linux/arm64/v8) ARCH=arm64 ;; \
        linux/arm/v7) ARCH=arm ;; \
        *) echo "unsupported platform: $TARGETPLATFORM" >&2; exit 1 ;; \
    esac && \
    TERRAFORM_ARCHIVE="terraform_${TERRAFORM_VERSION}_linux_${ARCH}.zip" && \
    wget -nv "https://releases.hashicorp.com/terraform/${TERRAFORM_VERSION}/${TERRAFORM_ARCHIVE}" && \
    wget -nv -O terraform_SHA256SUMS "https://releases.hashicorp.com/terraform/${TERRAFORM_VERSION}/terraform_${TERRAFORM_VERSION}_SHA256SUMS" && \
    grep " ${TERRAFORM_ARCHIVE}$" terraform_SHA256SUMS | sha256sum -c - && \
    mkdir -p /usr/local/bin/tf/versions/${TERRAFORM_VERSION} && \
    unzip "${TERRAFORM_ARCHIVE}" -d /usr/local/bin/tf/versions/${TERRAFORM_VERSION} && \
    ln -s /usr/local/bin/tf/versions/${TERRAFORM_VERSION}/terraform /usr/local/bin/terraform && \
    rm "${TERRAFORM_ARCHIVE}" terraform_SHA256SUMS

# Install conftest
ARG CONFTEST_VERSION
ENV CONFTEST_VERSION=${CONFTEST_VERSION}
COPY --from=arm-conftest /out/ /usr/local/bin/
RUN case "$TARGETPLATFORM" in \
        linux/amd64) ARCH=x86_64 ;; \
        linux/arm64|linux/arm64/v8) ARCH=arm64 ;; \
        linux/arm/v7) exit 0 ;; \
        *) echo "unsupported platform: $TARGETPLATFORM" >&2; exit 1 ;; \
    esac && \
    curl -LOs https://github.com/open-policy-agent/conftest/releases/download/v${CONFTEST_VERSION}/conftest_${CONFTEST_VERSION}_Linux_${ARCH}.tar.gz && \
    curl -LOs https://github.com/open-policy-agent/conftest/releases/download/v${CONFTEST_VERSION}/checksums.txt && \
    awk -v archive="conftest_${CONFTEST_VERSION}_Linux_${ARCH}.tar.gz" '$2 == archive' checksums.txt | sha256sum -c && \
    mkdir -p /usr/local/bin/cft/versions/${CONFTEST_VERSION} && \
    tar -C  /usr/local/bin/cft/versions/${CONFTEST_VERSION} -xzf conftest_${CONFTEST_VERSION}_Linux_${ARCH}.tar.gz && \
    # Generally Atlantis requires `conftest$version` command. But we use `conftest` command in test.
    # `conftest$version` command blocks upgrading conftest operation cause e2e test use this image.
    ln -s /usr/local/bin/cft/versions/${CONFTEST_VERSION}/conftest /usr/local/bin/conftest && \
    rm conftest_${CONFTEST_VERSION}_Linux_${ARCH}.tar.gz && \
    rm checksums.txt

RUN CHECKPOINT_DISABLE=1 terraform version && conftest --version && useradd -u 1001 -m atlantis

USER atlantis
