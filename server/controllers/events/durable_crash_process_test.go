//go:build unix

// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hashicorp/go-version"

	. "github.com/runatlantis/atlantis/testing"
)

// The helper is killed while a real Terraform apply is inside a local-exec
// provisioner. Its Terraform child outlives it and completes independently.
func TestDurableStorageCrashProcessHelper(t *testing.T) {
	if os.Getenv("ATLANTIS_DURABLE_CRASH_HELPER") != "1" {
		t.Skip("subprocess helper")
	}
	skipUnlessDurableE2E(t)
	s := startDurableServer(t, os.Getenv("ATLANTIS_DURABLE_REPO"), os.Getenv("ATLANTIS_DURABLE_SHA"), &durableE2E{DataDir: os.Getenv("ATLANTIS_DURABLE_DATA")})
	s.open(t, os.Getenv("ATLANTIS_DURABLE_SHA"))
	lastReplyContains(t, s, "Plan: 4 to add")
	s.comment(t, "atlantis apply")
}

func TestDurableStorageCrashDuringApplyAndUnlockRecovery(t *testing.T) {
	skipUnlessDurableE2E(t)
	versionOutput, err := exec.Command("terraform", "version").Output()
	Ok(t, err)
	match := versionRegex.FindStringSubmatch(string(versionOutput))
	if len(match) < 2 {
		t.Fatal("could not identify Terraform version")
	}
	installed := version.Must(version.NewVersion(match[1]))
	if installed.LessThan(version.Must(version.NewVersion("1.4.0"))) {
		t.Skip("terraform_data process test requires Terraform >= 1.4")
	}
	repoDir, _ := initializeRepo(t, "simple")
	signals := t.TempDir()
	ready, done := filepath.Join(signals, "entered"), filepath.Join(signals, "finished")
	resume := filepath.Join(signals, "resume")
	t.Cleanup(func() { _ = os.WriteFile(resume, nil, 0600) })
	pidFile := filepath.Join(signals, "terraform.pid")
	// terraform_data requires Terraform >= 1.4; this process test is independent
	// of the older-version restored-init argument tests.
	file := filepath.Join(repoDir, "crash.tf")
	configuration := fmt.Sprintf(`resource "terraform_data" "crash_probe" {
  provisioner "local-exec" {
    environment = {
      PROBE_PID = %q
      PROBE_READY = %q
      PROBE_RESUME = %q
      PROBE_DONE = %q
    }
    command = <<-SH
      echo "$PPID" > "$PROBE_PID"
      touch "$PROBE_READY"
      attempts=0
      until [ -f "$PROBE_RESUME" ]; do
        [ "$attempts" -lt 600 ] || exit 1
        attempts=$((attempts + 1))
        sleep 0.1
      done
      touch "$PROBE_DONE"
    SH
  }
}
`, pidFile, ready, resume, done)
	Ok(t, os.WriteFile(file, []byte(configuration), 0600))
	runCmd(t, repoDir, "git", "add", "crash.tf")
	runCmd(t, repoDir, "git", "commit", "-m", "controlled apply interruption")
	headSHA := strings.TrimSpace(runCmd(t, repoDir, "git", "rev-parse", "HEAD"))
	dataDir := t.TempDir()
	executable, err := os.Executable()
	Ok(t, err)
	child := exec.Command(executable, "-test.run=^TestDurableStorageCrashProcessHelper$", "-test.timeout=90s")
	child.Env = append(os.Environ(), "ATLANTIS_DURABLE_CRASH_HELPER=1", "ATLANTIS_DURABLE_REPO="+repoDir, "ATLANTIS_DURABLE_SHA="+headSHA, "ATLANTIS_DURABLE_DATA="+dataDir)
	output, err := os.Create(filepath.Join(signals, "helper.log"))
	Ok(t, err)
	defer output.Close()
	child.Stdout, child.Stderr = output, output
	Ok(t, child.Start())
	exited := make(chan error, 1)
	go func() { exited <- child.Wait() }()
	t.Cleanup(func() { _ = child.Process.Kill() })
	deadline := time.After(60 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		select {
		case err := <-exited:
			data, _ := os.ReadFile(output.Name())
			t.Fatalf("helper exited before apply interruption: %v\n%s", err, data)
		case <-deadline:
			t.Fatal("apply did not reach its provisioner")
		case <-time.After(20 * time.Millisecond):
		}
	}
	Ok(t, child.Process.Kill())
	Assert(t, <-exited != nil, "killed server process exited successfully")

	restarted := startDurableServer(t, repoDir, headSHA, &durableE2E{DataDir: dataDir})
	locks, err := restarted.storage.Store.List()
	Ok(t, err)
	Equals(t, 1, len(locks))
	pull := locks[0].Pull
	jobID, err := restarted.storage.Store.RecoveryJob(pull.BaseRepo, pull.Num)
	Ok(t, err)
	job, err := restarted.storage.Store.Job(jobID)
	Ok(t, err)
	Assert(t, job != nil, "the interrupted apply job was not persisted")
	Equals(t, "apply", job.Command)
	Equals(t, "running", job.State)
	for _, invocation := range []string{"atlantis apply", "atlantis plan"} {
		restarted.comment(t, invocation)
		lastReplyContains(t, restarted, `locked by "apply" for commit `+headSHA[:7]+`, which did not finish cleanly`)
	}
	latest, err := restarted.storage.Store.RecoveryJob(pull.BaseRepo, pull.Num)
	Ok(t, err)
	Equals(t, jobID, latest)
	restarted.comment(t, "atlantis unlock")
	lastReplyContains(t, restarted, "--confirm-stopped")

	// The child completes after the Atlantis process has died. Never attest
	// stopped execution until that fact has been established independently.
	Ok(t, os.WriteFile(resume, nil, 0600))
	deadline = time.After(30 * time.Second)
	for {
		if _, err := os.Stat(done); err == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("orphaned Terraform child did not complete")
		case <-time.After(20 * time.Millisecond):
		}
	}
	pidBytes, err := os.ReadFile(pidFile)
	Ok(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	Ok(t, err)
	deadline = time.After(10 * time.Second)
	for !terraformProcessExited(pid) {
		select {
		case <-deadline:
			t.Fatalf("Terraform child (PID %d) is still running", pid)
		case <-time.After(20 * time.Millisecond):
		}
	}

	restarted.comment(t, "atlantis unlock --confirm-stopped")
	lastReplyContains(t, restarted, "unlocked and plans discarded")
	job, err = restarted.storage.Store.Job(jobID)
	Ok(t, err)
	Assert(t, job != nil, "recovery removed the interrupted job")
	Equals(t, "interrupted", job.State)
	locks, err = restarted.storage.Store.List()
	Ok(t, err)
	Equals(t, 0, len(locks))
}

func terraformProcessExited(pid int) bool {
	if syscall.Kill(pid, 0) == syscall.ESRCH {
		return true
	}
	if runtime.GOOS != "linux" {
		return false
	}

	// An orphaned child can exit and keep its PID until the container reaps it.
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	return err == nil && strings.Contains(string(status), "\nState:\tZ")
}
