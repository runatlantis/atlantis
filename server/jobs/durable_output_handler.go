// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/logging"
)

// A viewer polls storage every pollInterval and reads at most readBatch bytes at a time.
const (
	pollInterval = 200 * time.Millisecond
	readBatch    = 1 << 20
)

// DurableOutputHandler reads history from storage; subscriptions hold no authoritative output.
type DurableOutputHandler struct {
	Service   *Service
	Logger    logging.SimpleLogging
	mu        sync.Mutex
	receivers map[chan string]subscription
}

type subscription struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// takeSubscription pairs one Register with one Deregister. The websocket multiplexor
// calls Register in a goroutine, so either can run first. The first creates the
// entry and the second removes it.
func (h *DurableOutputHandler) takeSubscription(receiver chan string) subscription {
	h.mu.Lock()
	defer h.mu.Unlock()
	if sub, ok := h.receivers[receiver]; ok {
		delete(h.receivers, receiver)
		return sub
	}
	if h.receivers == nil {
		h.receivers = map[chan string]subscription{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	sub := subscription{ctx: ctx, cancel: cancel}
	h.receivers[receiver] = sub
	return sub
}

func (h *DurableOutputHandler) Send(ctx command.ProjectContext, msg string, complete bool) {
	if complete || ctx.SuppressJobOutput || ctx.JobID == "" {
		return
	}
	if err := h.Service.AppendLog(ctx.JobID, msg); err != nil {
		ctx.Log.Err("persisting job output %q: %v", ctx.JobID, err)
	}
}

func (h *DurableOutputHandler) SendWorkflowHook(ctx models.WorkflowHookCommandContext, msg string, complete bool) {
	if ctx.SuppressJobOutput || complete {
		return
	}
	if err := h.Service.AppendLog(ctx.HookID, msg); err != nil {
		ctx.Log.Err("persisting workflow hook output %q: %v", ctx.HookID, err)
	}
}

func (h *DurableOutputHandler) Handle() {}

func (h *DurableOutputHandler) CleanUp(_ PullInfo) {}

func (h *DurableOutputHandler) IsKeyExists(id string) bool {
	job, err := h.Service.Store.Job(id)
	return err == nil && job != nil && !job.Private
}

func (h *DurableOutputHandler) Register(id string, receiver chan string) {
	sub := h.takeSubscription(receiver)
	ctx := sub.ctx
	defer close(receiver)
	defer sub.cancel()
	var offset int64
	var partial string
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	job, err := h.Service.Store.Job(id)
	if err != nil {
		h.reportReadError(ctx, id, receiver, err)
		return
	}
	if job == nil || job.Private {
		return
	}
	for {
		stream, data, err := h.Service.Store.ReadLogJournal(id, offset, readBatch)
		if err != nil {
			h.reportReadError(ctx, id, receiver, err)
			return
		}
		if stream == nil {
			sendLine(ctx, receiver, "Atlantis did not record output for this job.")
			return
		}
		if stream.DeletedAt != nil {
			sendLine(ctx, receiver, "This job's output has expired and was deleted.")
			return
		}
		lines := strings.Split(partial+string(data), "\n")
		partial = lines[len(lines)-1]
		lines = lines[:len(lines)-1]
		for _, line := range lines {
			if !sendLine(ctx, receiver, line) {
				return
			}
		}
		offset += int64(len(data))
		if len(data) != 0 {
			continue
		}
		if stream.SealedAt != nil {
			if partial != "" {
				sendLine(ctx, receiver, partial)
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (h *DurableOutputHandler) reportReadError(ctx context.Context, id string, receiver chan string, err error) {
	if h.Logger != nil {
		h.Logger.Err("reading durable job log %q: %v", id, err)
	}
	sendLine(ctx, receiver, "Atlantis could not read this job's log. See the server log for details.")
}

// sendLine reports whether the receiver took the line before it deregistered.
func sendLine(ctx context.Context, receiver chan string, line string) bool {
	select {
	case receiver <- line:
		return true
	case <-ctx.Done():
		return false
	}
}

func (h *DurableOutputHandler) Deregister(_ string, receiver chan string) {
	h.takeSubscription(receiver).cancel()
}

func (h *DurableOutputHandler) GetPullToJobMapping() []PullInfoWithJobIDs {
	rows, err := h.Service.Store.OpenPullJobs()
	if err != nil {
		if h.Logger != nil {
			h.Logger.Err("listing jobs for open pulls: %v", err)
		}
		return nil
	}
	groups := map[PullInfo][]JobIDInfo{}
	for _, j := range rows {
		_, repo := models.SplitRepoFullName(j.RepoFullName)
		p := PullInfo{PullNum: j.PullNumber, Repo: repo, RepoFullName: j.RepoFullName, ProjectName: j.ProjectName, Path: j.Path, Workspace: j.Workspace}
		groups[p] = append(groups[p], JobIDInfo{JobID: j.ID, Time: j.StartedAt, JobStep: j.Command, JobDescription: j.Description})
	}
	var result []PullInfoWithJobIDs
	for p, ids := range groups {
		result = append(result, PullInfoWithJobIDs{Pull: p, JobIDInfos: ids})
	}
	return result
}
