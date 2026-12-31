// SPDX-License-Identifier: Apache-2.0

package mockgh

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/google/go-github/v93/github"
)

type pull struct {
	id         int64
	number     int
	title      string
	headBranch string
	state      string
	createdAt  time.Time
}

type comment struct {
	id      int64
	body    string
	user    string
	created time.Time
}

type status struct {
	id          int64
	sha         string
	state       string
	context     string
	description string
	targetURL   string
	created     time.Time
}

// Status is a commit status as the e2e runner sees it.
type Status struct {
	ID        int64
	Context   string
	State     string
	UpdatedAt time.Time
}

// Hook is a registered webhook.
type Hook struct {
	ID  int64
	URL string
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("mock github: encoding response: %v", err)
	}
}

func (s *Server) userJSON(login string) *github.User {
	return &github.User{Login: &login, ID: new(int64(len(login))), Type: new("User")}
}

func (s *Server) repoJSON() *github.Repository {
	full := s.Owner + "/" + s.Repo
	return &github.Repository{
		ID:            new(int64(1)),
		Name:          &s.Repo,
		FullName:      &full,
		Owner:         s.userJSON(s.Owner),
		CloneURL:      new(s.CloneURL()),
		HTMLURL:       new(s.htmlURL(full)),
		DefaultBranch: new(DefaultBranch),
		Private:       new(true),
	}
}

// pullJSON renders p with its current head SHA, which follows the branch tip.
func (s *Server) pullJSON(p *pull) (*github.PullRequest, error) {
	headSHA, err := s.resolveRef(p.headBranch)
	if err != nil {
		return nil, err
	}
	baseSHA, err := s.resolveRef(DefaultBranch)
	if err != nil {
		return nil, err
	}
	repo := s.repoJSON()
	return &github.PullRequest{
		ID:        &p.id,
		Number:    &p.number,
		State:     &p.state,
		Title:     &p.title,
		Body:      new(""),
		HTMLURL:   new(s.htmlURL(fmt.Sprintf("%s/%s/pull/%d", s.Owner, s.Repo, p.number))),
		User:      s.userJSON(s.UserLogin),
		CreatedAt: &github.Timestamp{Time: p.createdAt},
		UpdatedAt: &github.Timestamp{Time: time.Now()},
		Head: &github.PullRequestBranch{
			Ref:  &p.headBranch,
			SHA:  &headSHA,
			Repo: repo,
			User: s.userJSON(s.Owner),
		},
		Base: &github.PullRequestBranch{
			Ref:  new(DefaultBranch),
			SHA:  &baseSHA,
			Repo: repo,
			User: s.userJSON(s.Owner),
		},
		Mergeable:      new(true),
		MergeableState: new("clean"),
	}, nil
}

func (s *Server) lookupPull(r *http.Request) (*pull, bool) {
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pulls[n]
	return p, ok
}

func notFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
}

func (s *Server) handleGetPull(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupPull(r)
	if !ok {
		notFound(w)
		return
	}
	pr, err := s.pullJSON(p)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, pr)
}

func (s *Server) handleEditPull(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupPull(r)
	if !ok {
		notFound(w)
		return
	}
	var body struct {
		State string `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	if body.State != "" {
		s.mu.Lock()
		p.state = body.State
		s.mu.Unlock()
	}
	pr, err := s.pullJSON(p)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, pr)
}

func (s *Server) handleListPullFiles(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupPull(r)
	if !ok {
		notFound(w)
		return
	}
	files, err := s.changedFiles(DefaultBranch, "refs/heads/"+p.headBranch)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	if files == nil {
		files = []changedFile{}
	}
	writeJSON(w, http.StatusOK, files)
}

// handleGetContents serves single file downloads, which Atlantis uses to read
// atlantis.yaml without cloning.
func (s *Server) handleGetContents(w http.ResponseWriter, r *http.Request) {
	ref := r.URL.Query().Get("ref")
	if ref == "" {
		ref = DefaultBranch
	}
	path := r.PathValue("path")
	content, ok := s.fileAt(ref, path)
	if !ok {
		notFound(w)
		return
	}
	writeJSON(w, http.StatusOK, &github.RepositoryContent{
		Type:     new("file"),
		Name:     new(filepath.Base(path)),
		Path:     &path,
		Size:     new(len(content)),
		Encoding: new("base64"),
		Content:  new(base64.StdEncoding.EncodeToString(content)),
	})
}

func (s *Server) handleEmptyList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, []any{})
}

func (s *Server) handleGetRepo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.repoJSON())
}

func (s *Server) handleRateLimit(w http.ResponseWriter, _ *http.Request) {
	limit := map[string]int{"limit": 5000, "remaining": 5000, "reset": int(time.Now().Add(time.Hour).Unix())}
	writeJSON(w, http.StatusOK, map[string]any{
		"resources": map[string]any{"core": limit, "graphql": limit},
		"rate":      limit,
	})
}

func (s *Server) handleGetUser(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.userJSON(s.BotLogin))
}

func (s *Server) handleCreateStatus(w http.ResponseWriter, r *http.Request) {
	var body struct {
		State       string `json:"state"`
		Context     string `json:"context"`
		Description string `json:"description"`
		TargetURL   string `json:"target_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	if len(body.Context) > 255 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Validation Failed: context is too long"})
		return
	}
	sha, err := s.resolveRef(r.PathValue("sha"))
	if err != nil {
		notFound(w)
		return
	}
	s.mu.Lock()
	st := &status{
		id:          s.newIDLocked(),
		sha:         sha,
		state:       body.State,
		context:     body.Context,
		description: body.Description,
		targetURL:   body.TargetURL,
		created:     time.Now(),
	}
	s.statuses[sha] = append(s.statuses[sha], st)
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, s.statusJSON(st))
}

func (s *Server) statusJSON(st *status) *github.RepoStatus {
	return &github.RepoStatus{
		ID:          &st.id,
		State:       &st.state,
		Context:     &st.context,
		Description: &st.description,
		TargetURL:   &st.targetURL,
		CreatedAt:   &github.Timestamp{Time: st.created},
		UpdatedAt:   &github.Timestamp{Time: st.created},
	}
}

// latestStatuses returns the newest status per context, like GitHub's
// combined status does.
func (s *Server) latestStatuses(sha string) []*status {
	s.mu.Lock()
	defer s.mu.Unlock()
	latest := map[string]*status{}
	for _, st := range s.statuses[sha] {
		if cur, ok := latest[st.context]; !ok || st.id > cur.id {
			latest[st.context] = st
		}
	}
	out := make([]*status, 0, len(latest))
	for _, st := range latest {
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].context < out[j].context })
	return out
}

func combinedState(statuses []*status) string {
	state := "success"
	if len(statuses) == 0 {
		return "pending"
	}
	for _, st := range statuses {
		switch st.state {
		case "failure", "error":
			return "failure"
		case "pending":
			state = "pending"
		}
	}
	return state
}

func (s *Server) handleCombinedStatus(w http.ResponseWriter, r *http.Request) {
	sha, err := s.resolveRef(r.PathValue("ref"))
	if err != nil {
		notFound(w)
		return
	}
	statuses := s.latestStatuses(sha)
	rendered := make([]*github.RepoStatus, 0, len(statuses))
	for _, st := range statuses {
		rendered = append(rendered, s.statusJSON(st))
	}
	writeJSON(w, http.StatusOK, &github.CombinedStatus{
		State:      new(combinedState(statuses)),
		SHA:        &sha,
		TotalCount: new(len(rendered)),
		Statuses:   rendered,
	})
}

func (s *Server) commentJSON(prNumber int, c *comment) *github.IssueComment {
	return &github.IssueComment{
		ID:        &c.id,
		Body:      &c.body,
		User:      s.userJSON(c.user),
		CreatedAt: &github.Timestamp{Time: c.created},
		UpdatedAt: &github.Timestamp{Time: c.created},
		HTMLURL:   new(s.htmlURL(fmt.Sprintf("%s/%s/pull/%d#issuecomment-%d", s.Owner, s.Repo, prNumber, c.id))),
	}
}

func (s *Server) handleListComments(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupPull(r)
	if !ok {
		notFound(w)
		return
	}
	s.mu.Lock()
	out := make([]*github.IssueComment, 0, len(s.comments[p.number]))
	for _, c := range s.comments[p.number] {
		out = append(out, s.commentJSON(p.number, c))
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateComment(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupPull(r)
	if !ok {
		notFound(w)
		return
	}
	var body struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	// Comments from Atlantis never trigger a webhook command in these tests.
	c := s.addComment(p.number, s.BotLogin, body.Body)
	writeJSON(w, http.StatusCreated, s.commentJSON(p.number, c))
}

func (s *Server) addComment(prNumber int, user, body string) *comment {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := &comment{id: s.newIDLocked(), body: body, user: user, created: time.Now()}
	s.comments[prNumber] = append(s.comments[prNumber], c)
	return c
}

func (s *Server) handleReaction(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusCreated, map[string]any{"id": 1, "content": "eyes"})
}

// handleGraphQL is intentionally unimplemented. Plan flows don't use GraphQL,
// so any query is recorded as unhandled and fails the run loudly.
func (s *Server) handleGraphQL(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query string `json:"query"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	s.unhandled = append(s.unhandled, "POST /api/graphql "+body.Query)
	s.mu.Unlock()
	log.Printf("mock github: unhandled graphql query %s", body.Query)
	writeJSON(w, http.StatusOK, map[string]any{"errors": []map[string]string{{"message": "mock github: graphql not implemented"}}})
}

// ---- webhook delivery ----

// AddHook registers a webhook URL and returns its ID.
func (s *Server) AddHook(url string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.newIDLocked()
	s.hooks[id] = url
	return id
}

// ListHooks returns the registered webhooks.
func (s *Server) ListHooks() []Hook {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Hook
	for id, url := range s.hooks {
		out = append(out, Hook{ID: id, URL: url})
	}
	slices.SortFunc(out, func(a, b Hook) int { return int(a.ID - b.ID) })
	return out
}

// DeleteHook removes a webhook.
func (s *Server) DeleteHook(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.hooks[id]; !ok {
		return fmt.Errorf("hook %d not found", id)
	}
	delete(s.hooks, id)
	return nil
}

// deliver posts a webhook to every registered hook in the background,
// retrying while the receiver is still starting.
func (s *Server) deliver(event string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		log.Printf("mock github: marshalling %s webhook: %v", event, err)
		return
	}
	for _, hook := range s.ListHooks() {
		go s.deliverTo(hook.URL, event, data)
	}
}

func (s *Server) deliverTo(url, event string, data []byte) {
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(data))
		if err != nil {
			log.Printf("mock github: building %s webhook request: %v", event, err)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GitHub-Event", event)
		s.mu.Lock()
		delivery := s.newIDLocked()
		s.mu.Unlock()
		req.Header.Set("X-GitHub-Delivery", strconv.FormatInt(delivery, 10))

		resp, err := s.webhookClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < 500 {
				return
			}
			err = fmt.Errorf("status %d", resp.StatusCode)
		}
		lastErr = err
		time.Sleep(time.Duration(attempt+1) * 200 * time.Millisecond)
	}
	log.Printf("mock github: delivering %s webhook to %s: %v", event, url, lastErr)
}

// ---- operations used by the e2e runner ----

// CreatePull opens a pull request from branch, which must already have been
// pushed, and delivers the pull_request opened webhook.
func (s *Server) CreatePull(title, branch string) (string, int, error) {
	if _, err := s.resolveRef(branch); err != nil {
		return "", 0, err
	}
	s.mu.Lock()
	p := &pull{
		id:         s.newIDLocked(),
		number:     s.nextPull,
		title:      title,
		headBranch: branch,
		state:      "open",
		createdAt:  time.Now(),
	}
	s.nextPull++
	s.pulls[p.number] = p
	s.mu.Unlock()

	pr, err := s.pullJSON(p)
	if err != nil {
		return "", 0, err
	}
	s.deliver("pull_request", &github.PullRequestEvent{
		Action:      new("opened"),
		Number:      &p.number,
		PullRequest: pr,
		Repo:        s.repoJSON(),
		Sender:      s.userJSON(s.UserLogin),
	})
	return pr.GetHTMLURL(), p.number, nil
}

// ClosePull closes a pull request and delivers the pull_request closed webhook.
func (s *Server) ClosePull(number int) error {
	s.mu.Lock()
	p, ok := s.pulls[number]
	if ok {
		p.state = "closed"
	}
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("pull request %d not found", number)
	}
	pr, err := s.pullJSON(p)
	if err != nil {
		return err
	}
	s.deliver("pull_request", &github.PullRequestEvent{
		Action:      new("closed"),
		Number:      &p.number,
		PullRequest: pr,
		Repo:        s.repoJSON(),
		Sender:      s.userJSON(s.UserLogin),
	})
	return nil
}

// PostComment adds a comment as the e2e user and delivers the issue_comment
// created webhook, which is how Atlantis receives commands.
func (s *Server) PostComment(number int, body string) error {
	s.mu.Lock()
	p, ok := s.pulls[number]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("pull request %d not found", number)
	}
	c := s.addComment(number, s.UserLogin, body)
	s.deliver("issue_comment", &github.IssueCommentEvent{
		Action: new("created"),
		Issue: &github.Issue{
			Number:           &number,
			State:            &p.state,
			User:             s.userJSON(s.UserLogin),
			HTMLURL:          new(s.htmlURL(fmt.Sprintf("%s/%s/pull/%d", s.Owner, s.Repo, number))),
			PullRequestLinks: &github.PullRequestLinks{URL: new(s.htmlURL(fmt.Sprintf("api/v3/repos/%s/%s/pulls/%d", s.Owner, s.Repo, number)))},
		},
		Comment: s.commentJSON(number, c),
		Repo:    s.repoJSON(),
		Sender:  s.userJSON(s.UserLogin),
	})
	return nil
}

// Comments returns the comment bodies on a pull request.
func (s *Server) Comments(number int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, c := range s.comments[number] {
		out = append(out, c.body)
	}
	return out
}

// Statuses returns the newest commit status per context for a branch or SHA.
func (s *Server) Statuses(ref string) ([]Status, error) {
	sha, err := s.resolveRef(ref)
	if err != nil {
		return nil, err
	}
	var out []Status
	for _, st := range s.latestStatuses(sha) {
		out = append(out, Status{ID: st.id, Context: st.context, State: st.state, UpdatedAt: st.created})
	}
	return out, nil
}
