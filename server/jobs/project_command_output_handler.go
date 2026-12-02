// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"sync"
	"time"

	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/logging"
)

type OutputBuffer struct {
	OperationComplete bool
	Buffer            []string
}

type PullInfo struct {
	PullNum      int
	Repo         string
	RepoFullName string
	ProjectName  string
	Path         string
	Workspace    string
}

type JobIDInfo struct {
	JobID          string
	JobIDUrl       string
	JobDescription string
	Time           time.Time
	TimeFormatted  string
	JobStep        string
}

type PullInfoWithJobIDs struct {
	Pull       PullInfo
	JobIDInfos []JobIDInfo
}

type JobInfo struct {
	PullInfo
	HeadCommit     string
	JobDescription string
	JobStep        string
}

type ProjectCmdOutputLine struct {
	JobID             string
	JobInfo           JobInfo
	Line              string
	OperationComplete bool
}

// AsyncProjectCommandOutputHandler is a handler to transport terraform client
// outputs to the front end.
type AsyncProjectCommandOutputHandler struct {
	projectCmdOutput chan *ProjectCmdOutputLine

	projectOutputBuffers     map[string]OutputBuffer
	projectOutputBuffersLock sync.RWMutex

	receiverBuffers     map[string]map[chan string]bool
	receiverBuffersLock sync.RWMutex

	logger logging.SimpleLogging

	// Tracks all the jobs for a pull request which is used for clean up after a pull request is closed.
	pullToJobMapping sync.Map
}

//go:generate go tool pegomock generate --package mocks -o mocks/mock_project_command_output_handler.go ProjectCommandOutputHandler

type ProjectCommandOutputHandler interface {
	// Send will enqueue the msg and wait for Handle() to receive the message.
	Send(ctx command.ProjectContext, msg string, operationComplete bool)

	SendWorkflowHook(ctx models.WorkflowHookCommandContext, msg string, operationComplete bool)

	// Register registers a channel and blocks until it is caught up. Callers should call this asynchronously when attempting
	// to read the channel in the same goroutine. Closing done abandons the backfill and skips registration once the
	// receiver stops reading; a nil done never fires.
	Register(jobID string, receiver chan string, done <-chan struct{})

	// Deregister removes a channel from successive updates and closes it.
	Deregister(jobID string, receiver chan string)

	IsKeyExists(key string) bool

	// Listens for msg from channel
	Handle()

	// Cleans up resources for a pull
	CleanUp(pullInfo PullInfo)

	// Returns a map from Pull Requests to Jobs
	GetPullToJobMapping() []PullInfoWithJobIDs
}

func NewAsyncProjectCommandOutputHandler(
	projectCmdOutput chan *ProjectCmdOutputLine,
	logger logging.SimpleLogging,
) ProjectCommandOutputHandler {
	return &AsyncProjectCommandOutputHandler{
		projectCmdOutput:     projectCmdOutput,
		logger:               logger,
		receiverBuffers:      map[string]map[chan string]bool{},
		projectOutputBuffers: map[string]OutputBuffer{},
		pullToJobMapping:     sync.Map{},
	}
}

func (p *AsyncProjectCommandOutputHandler) GetPullToJobMapping() []PullInfoWithJobIDs {
	var pullToJobMappings []PullInfoWithJobIDs

	p.pullToJobMapping.Range(func(key, value any) bool {
		pullInfo := key.(PullInfo)
		jobIDSyncMap := value.(*sync.Map)

		var jobIDInfos []JobIDInfo
		jobIDSyncMap.Range(func(_, v any) bool {
			jobIDInfos = append(jobIDInfos, v.(JobIDInfo))
			return true
		})

		pullToJobMappings = append(pullToJobMappings, PullInfoWithJobIDs{
			Pull:       pullInfo,
			JobIDInfos: jobIDInfos,
		})
		return true
	})

	return pullToJobMappings
}

func (p *AsyncProjectCommandOutputHandler) IsKeyExists(key string) bool {
	p.projectOutputBuffersLock.RLock()
	defer p.projectOutputBuffersLock.RUnlock()
	_, ok := p.projectOutputBuffers[key]
	return ok
}

func (p *AsyncProjectCommandOutputHandler) Send(ctx command.ProjectContext, msg string, operationComplete bool) {
	p.projectCmdOutput <- &ProjectCmdOutputLine{
		JobID: ctx.JobID,
		JobInfo: JobInfo{
			HeadCommit: ctx.Pull.HeadCommit,
			PullInfo: PullInfo{
				PullNum:      ctx.Pull.Num,
				Repo:         ctx.BaseRepo.Name,
				RepoFullName: ctx.BaseRepo.FullName,
				ProjectName:  ctx.ProjectName,
				Path:         ctx.RepoRelDir,
				Workspace:    ctx.Workspace,
			},
			JobStep: ctx.CommandName.String(),
		},
		Line:              msg,
		OperationComplete: operationComplete,
	}
}

func (p *AsyncProjectCommandOutputHandler) SendWorkflowHook(ctx models.WorkflowHookCommandContext, msg string, operationComplete bool) {
	p.projectCmdOutput <- &ProjectCmdOutputLine{
		JobID: ctx.HookID,
		JobInfo: JobInfo{
			HeadCommit: ctx.Pull.HeadCommit,
			PullInfo: PullInfo{
				PullNum:      ctx.Pull.Num,
				Repo:         ctx.BaseRepo.Name,
				RepoFullName: ctx.BaseRepo.FullName,
			},
			JobDescription: ctx.HookDescription,
			JobStep:        ctx.HookStepName,
		},
		Line:              msg,
		OperationComplete: operationComplete,
	}
}

func (p *AsyncProjectCommandOutputHandler) Register(jobID string, receiver chan string, done <-chan struct{}) {
	p.addChan(receiver, jobID, done)
}

func (p *AsyncProjectCommandOutputHandler) Handle() {
	for msg := range p.projectCmdOutput {
		if msg.OperationComplete {
			p.completeJob(msg.JobID)
			continue
		}

		// Add job to pullToJob mapping
		if _, ok := p.pullToJobMapping.Load(msg.JobInfo.PullInfo); !ok {
			p.pullToJobMapping.Store(msg.JobInfo.PullInfo, &sync.Map{})
		}
		value, _ := p.pullToJobMapping.Load(msg.JobInfo.PullInfo)
		jobMapping := value.(*sync.Map)
		jobMapping.Store(msg.JobID, JobIDInfo{
			JobID:          msg.JobID,
			JobDescription: msg.JobInfo.JobDescription,
			Time:           time.Now(),
			JobStep:        msg.JobInfo.JobStep,
		})

		// Forward new message to all receiver channels and output buffer
		p.writeLogLine(msg.JobID, msg.Line)
	}
}

func (p *AsyncProjectCommandOutputHandler) completeJob(jobID string) {
	p.projectOutputBuffersLock.Lock()
	p.receiverBuffersLock.Lock()
	defer func() {
		p.projectOutputBuffersLock.Unlock()
		p.receiverBuffersLock.Unlock()
	}()

	// Update operation status to complete
	if outputBuffer, ok := p.projectOutputBuffers[jobID]; ok {
		outputBuffer.OperationComplete = true
		p.projectOutputBuffers[jobID] = outputBuffer
	}

	// Close active receiver channels
	if openChannels, ok := p.receiverBuffers[jobID]; ok {
		for ch := range openChannels {
			close(ch)
		}
	}

}

// addChan backfills ch with the buffered output, then registers it for new
// lines. Lines keep arriving while the backfill blocks on a slow receiver, so
// it backfills until it has caught up with the buffer, and only then, under
// the locks writeLogLine and completeJob hold, registers ch or closes it if
// the job has finished. No line is skipped or sent out of order, and no send
// that can block happens under a lock. Closing done stops it: the receiver
// has gone, so a blocked backfill send would otherwise leak this goroutine.
func (p *AsyncProjectCommandOutputHandler) addChan(ch chan string, jobID string, done <-chan struct{}) {
	sent := 0
	for {
		p.projectOutputBuffersLock.RLock()
		lines := p.projectOutputBuffers[jobID].Buffer
		p.projectOutputBuffersLock.RUnlock()

		for ; sent < len(lines); sent++ {
			select {
			case ch <- lines[sent]:
			case <-done:
				return
			}
		}

		if p.registerIfCaughtUp(ch, jobID, sent, done) {
			return
		}
	}
}

// registerIfCaughtUp registers ch, or closes it if the job has finished, as
// long as ch has been sent every buffered line. It reports false if lines
// arrived since, which the caller must send first. It takes the locks in the
// order completeJob does.
func (p *AsyncProjectCommandOutputHandler) registerIfCaughtUp(ch chan string, jobID string, sent int, done <-chan struct{}) bool {
	p.projectOutputBuffersLock.RLock()
	defer p.projectOutputBuffersLock.RUnlock()
	p.receiverBuffersLock.Lock()
	defer p.receiverBuffersLock.Unlock()

	outputBuffer := p.projectOutputBuffers[jobID]
	if len(outputBuffer.Buffer) > sent {
		return false
	}
	// Checked under the lock that Deregister takes, so a receiver that left
	// is either skipped here or removed by its Deregister afterwards.
	select {
	case <-done:
		return true
	default:
	}
	if outputBuffer.OperationComplete {
		close(ch)
		return true
	}
	if p.receiverBuffers[jobID] == nil {
		p.receiverBuffers[jobID] = map[chan string]bool{}
	}
	p.receiverBuffers[jobID][ch] = true
	return true
}

// writeLogLine appends line to the buffer and sends it to every registered
// receiver, in one critical section so that addChan sees each line either in
// the buffer it backfills from or through registration, never neither. It
// takes the locks in the order completeJob does, and its sends never block.
func (p *AsyncProjectCommandOutputHandler) writeLogLine(jobID string, line string) {
	p.projectOutputBuffersLock.Lock()
	defer p.projectOutputBuffersLock.Unlock()
	p.receiverBuffersLock.Lock()
	defer p.receiverBuffersLock.Unlock()

	for ch := range p.receiverBuffers[jobID] {
		select {
		case ch <- line:
		default:
			// Drop a receiver whose buffer is full rather than block every
			// other job's output on it. Close it as well: nothing else will,
			// so its Writer would otherwise wait forever for lines that never
			// come instead of ending the websocket.
			delete(p.receiverBuffers[jobID], ch)
			close(ch)
			p.logger.Warn("dropped a job log receiver for job %q because its buffer is full", jobID)
		}
	}

	outputBuffer := p.projectOutputBuffers[jobID]
	outputBuffer.Buffer = append(outputBuffer.Buffer, line)
	p.projectOutputBuffers[jobID] = outputBuffer
}

// Remove channel, so client no longer receives Terraform output
func (p *AsyncProjectCommandOutputHandler) Deregister(jobID string, ch chan string) {
	p.logger.Debug("Removing channel for %s", jobID)
	p.receiverBuffersLock.Lock()
	delete(p.receiverBuffers[jobID], ch)
	p.receiverBuffersLock.Unlock()
}

func (p *AsyncProjectCommandOutputHandler) GetReceiverBufferForPull(jobID string) map[chan string]bool {
	p.receiverBuffersLock.RLock()
	defer p.receiverBuffersLock.RUnlock()
	return p.receiverBuffers[jobID]
}

func (p *AsyncProjectCommandOutputHandler) GetProjectOutputBuffer(jobID string) OutputBuffer {
	p.projectOutputBuffersLock.RLock()
	defer p.projectOutputBuffersLock.RUnlock()
	return p.projectOutputBuffers[jobID]
}

func (p *AsyncProjectCommandOutputHandler) GetJobIDMapForPull(pullInfo PullInfo) map[string]JobIDInfo {
	result := make(map[string]JobIDInfo)
	if value, ok := p.pullToJobMapping.Load(pullInfo); ok {
		jobIDSyncMap := value.(*sync.Map)
		jobIDSyncMap.Range(func(k, v any) bool {
			result[k.(string)] = v.(JobIDInfo)
			return true
		})
		return result
	}
	return nil
}

func (p *AsyncProjectCommandOutputHandler) CleanUp(pullInfo PullInfo) {
	if value, ok := p.pullToJobMapping.Load(pullInfo); ok {
		jobIDSyncMap := value.(*sync.Map)
		jobIDSyncMap.Range(func(k, _ any) bool {
			jobID := k.(string)
			p.projectOutputBuffersLock.Lock()
			delete(p.projectOutputBuffers, jobID)
			p.projectOutputBuffersLock.Unlock()

			p.receiverBuffersLock.Lock()
			delete(p.receiverBuffers, jobID)
			p.receiverBuffersLock.Unlock()
			return true
		})
		// Remove job mapping
		p.pullToJobMapping.Delete(pullInfo)
	}
}

// NoopProjectOutputHandler is a mock that doesn't do anything
type NoopProjectOutputHandler struct{}

func (p *NoopProjectOutputHandler) Send(_ command.ProjectContext, _ string, _ bool) {
}

func (p *NoopProjectOutputHandler) SendWorkflowHook(_ models.WorkflowHookCommandContext, _ string, _ bool) {
}

func (p *NoopProjectOutputHandler) Register(_ string, _ chan string, _ <-chan struct{}) {}

func (p *NoopProjectOutputHandler) Deregister(_ string, _ chan string) {}

func (p *NoopProjectOutputHandler) Handle() {
}

func (p *NoopProjectOutputHandler) CleanUp(_ PullInfo) {
}

func (p *NoopProjectOutputHandler) IsKeyExists(_ string) bool {
	return false
}

func (p *NoopProjectOutputHandler) GetPullToJobMapping() []PullInfoWithJobIDs {
	return []PullInfoWithJobIDs{}
}
