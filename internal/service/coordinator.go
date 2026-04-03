package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/taskron/internal/domain"
	"github.com/taskron/pkg/logger"
	"github.com/taskron/pkg/metrics"
)

const (
	HeartbeatTimeout = 30 * time.Second
	DispatchInterval = 2 * time.Second
	maxJobHistory    = 1000

	keyPrefixJob   = "job:"
	keyPrefixNode  = "node:"
	keyPrefixToken = "token:"
	keyAdminKey    = "admin:key"
)

// CoordinatorService manages job and node state, dispatch logic, and persistence
type CoordinatorService struct {
	mu      sync.RWMutex
	jobs    map[string]*domain.Job
	nodes   map[string]*domain.Node
	tokens  map[string]*domain.Token
	queue   []*domain.Job
	db      *Store
	matcher *MatcherService
}

// NewCoordinatorService creates and initializes a coordinator service.
// Background goroutines stop when ctx is cancelled.
func NewCoordinatorService(ctx context.Context, dataDir string) (*CoordinatorService, error) {
	db, err := NewStore(ctx, dataDir+"/taskron.db")
	if err != nil {
		return nil, fmt.Errorf("coordinator: store: %w", err)
	}

	c := &CoordinatorService{
		jobs:    make(map[string]*domain.Job),
		nodes:   make(map[string]*domain.Node),
		tokens:  make(map[string]*domain.Token),
		queue:   make([]*domain.Job, 0),
		db:      db,
		matcher: NewMatcherService(),
	}

	c.loadFromStore()
	go c.dispatchLoop(ctx)
	go c.heartbeatWatcher(ctx)
	return c, nil
}

func (c *CoordinatorService) loadFromStore() {
	jobKeys := c.db.Keys(keyPrefixJob)
	restored := 0
	for _, k := range jobKeys {
		var job domain.Job
		if ok, err := c.db.Get(k, &job); ok && err == nil {
			c.jobs[job.ID] = &job
			if job.Status == domain.JobStatusPending || job.Status == domain.JobStatusRetrying || job.Status == domain.JobStatusRunning {
				job.Status = domain.JobStatusPending
				job.NodeID = ""
				job.StartedAt = nil
				c.queue = append(c.queue, &job)
			}
			restored++
		}
	}
	if restored > 0 {
		logger.Info("restored jobs from store", map[string]interface{}{"count": restored})
	}

	tokenKeys := c.db.Keys(keyPrefixToken)
	for _, k := range tokenKeys {
		var tok domain.Token
		if ok, err := c.db.Get(k, &tok); ok && err == nil {
			c.tokens[tok.ID] = &tok
		}
	}
}

// LoadOrCreateAdminKey returns the admin key to use.
// If provided is non-empty it is stored and returned.
// Otherwise the persisted key is returned, or a new one is generated, stored, and returned.
// The second return value is true only when a brand-new key was generated.
func (c *CoordinatorService) LoadOrCreateAdminKey(provided string) (string, bool) {
	if provided != "" {
		c.db.Set(keyAdminKey, provided)
		return provided, false
	}
	var stored string
	if ok, _ := c.db.Get(keyAdminKey, &stored); ok && stored != "" {
		return stored, false
	}
	b := make([]byte, 16)
	rand.Read(b)
	key := fmt.Sprintf("admin-%x", b)
	c.db.Set(keyAdminKey, key)
	return key, true
}

// GenerateToken creates a new single-use token
func (c *CoordinatorService) GenerateToken() *domain.Token {
	tok := &domain.Token{
		ID:        newID("tkn"),
		CreatedAt: time.Now(),
	}
	c.mu.Lock()
	c.tokens[tok.ID] = tok
	c.mu.Unlock()
	go c.persistToken(tok)
	logger.Info("token generated", map[string]interface{}{"token_id": tok.ID})
	return tok
}

// ListTokens returns all tokens
func (c *CoordinatorService) ListTokens() []*domain.Token {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]*domain.Token, 0, len(c.tokens))
	for _, t := range c.tokens {
		out = append(out, t)
	}
	return out
}

// SubmitJob validates the token and adds a new job atomically.
// The token is consumed on success and cannot be reused.
func (c *CoordinatorService) SubmitJob(tokenID string, req domain.JobSubmitRequest) (*domain.Job, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	tok, ok := c.tokens[tokenID]
	if !ok {
		return nil, fmt.Errorf("invalid token")
	}
	if tok.UsedAt != nil {
		return nil, fmt.Errorf("token already used")
	}

	job := &domain.Job{
		ID:           newID("job"),
		Command:      req.Command,
		Args:         req.Args,
		Env:          req.Env,
		Requirements: req.Requirements,
		TimeoutSecs:  req.TimeoutSecs,
		MaxRetries:   req.MaxRetries,
		Status:       domain.JobStatusPending,
		CreatedAt:    time.Now(),
	}
	if job.TimeoutSecs == 0 {
		job.TimeoutSecs = 60
	}

	now := time.Now()
	tok.UsedAt = &now
	tok.JobID = job.ID

	c.jobs[job.ID] = job
	c.queue = append(c.queue, job)
	c.pruneCompleted()

	go c.persist(job)
	go c.persistToken(tok)

	metrics.JobsSubmitted.Inc()
	logger.Info("job submitted", map[string]interface{}{"job_id": job.ID, "command": job.Command, "token_id": tokenID})
	return job, nil
}

// pruneCompleted removes the oldest completed/failed jobs when total exceeds maxJobHistory.
// Must be called under c.mu.Lock(). Jobs are removed from memory only; the store retains them.
func (c *CoordinatorService) pruneCompleted() {
	if len(c.jobs) <= maxJobHistory {
		return
	}
	type entry struct {
		id  string
		job *domain.Job
	}
	var candidates []entry
	for id, job := range c.jobs {
		if job.Status == domain.JobStatusCompleted || job.Status == domain.JobStatusFailed {
			candidates = append(candidates, entry{id, job})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].job.CreatedAt.Before(candidates[j].job.CreatedAt)
	})
	toRemove := len(c.jobs) - maxJobHistory
	removed := 0
	for i := 0; i < len(candidates) && removed < toRemove; i++ {
		delete(c.jobs, candidates[i].id)
		removed++
	}
	if removed > 0 {
		logger.Info("pruned old completed jobs from memory", map[string]interface{}{"count": removed})
	}
}

// GetJob retrieves a job by ID
func (c *CoordinatorService) GetJob(id string) (*domain.Job, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	j, ok := c.jobs[id]
	return j, ok
}

// ListJobs returns all in-memory jobs
func (c *CoordinatorService) ListJobs() []*domain.Job {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]*domain.Job, 0, len(c.jobs))
	for _, j := range c.jobs {
		out = append(out, j)
	}
	return out
}

// CompleteJob marks a job as complete and handles retry logic
func (c *CoordinatorService) CompleteJob(req domain.JobResultRequest) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	job, ok := c.jobs[req.JobID]
	if !ok {
		return fmt.Errorf("job %s not found", req.JobID)
	}
	node, ok := c.nodes[req.NodeID]
	if !ok {
		return fmt.Errorf("node %s not found", req.NodeID)
	}
	now := time.Now()
	job.FinishedAt = &now
	job.Output = req.Output

	if req.ExitCode == 0 && req.Error == "" {
		job.Status = domain.JobStatusCompleted
		if job.StartedAt != nil {
			metrics.JobDuration.WithLabelValues("completed").Observe(now.Sub(*job.StartedAt).Seconds())
		}
		metrics.JobsTerminated.WithLabelValues("completed").Inc()
		logger.Info("job completed", map[string]interface{}{"job_id": job.ID, "node_id": req.NodeID})
	} else {
		job.Error = req.Error
		if job.RetryCount < job.MaxRetries {
			job.RetryCount++
			job.Status = domain.JobStatusRetrying
			job.NodeID = ""
			job.StartedAt = nil
			job.FinishedAt = nil
			c.queue = append(c.queue, job)
			logger.Warn("job failed retrying", map[string]interface{}{"job_id": job.ID, "retry": job.RetryCount})
		} else {
			job.Status = domain.JobStatusFailed
			if job.StartedAt != nil {
				metrics.JobDuration.WithLabelValues("failed").Observe(now.Sub(*job.StartedAt).Seconds())
			}
			metrics.JobsTerminated.WithLabelValues("failed").Inc()
			logger.Error("job permanently failed", map[string]interface{}{"job_id": job.ID})
		}
	}
	node.Status = domain.NodeStatusIdle
	node.CurrentJobID = ""
	go c.persist(job)
	go c.persistNode(node)
	return nil
}

// RegisterNode adds or re-activates a worker node.
// If an offline node with the same hostname already exists it is reused,
// preventing ghost node accumulation on worker restarts.
func (c *CoordinatorService) RegisterNode(req domain.NodeRegisterRequest) *domain.Node {
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, n := range c.nodes {
		if n.Hostname == req.Hostname && n.Status == domain.NodeStatusOffline {
			n.OS = req.OS
			n.CPUCores = req.CPUCores
			n.MemoryMB = req.MemoryMB
			n.Tags = req.Tags
			n.Status = domain.NodeStatusIdle
			n.LastHeartbeat = time.Now()
			n.CurrentJobID = ""
			go c.persistNode(n)
			logger.Info("node re-registered", map[string]interface{}{"node_id": n.ID, "hostname": n.Hostname})
			return n
		}
	}

	node := &domain.Node{
		ID:            newID("node"),
		Hostname:      req.Hostname,
		OS:            req.OS,
		CPUCores:      req.CPUCores,
		MemoryMB:      req.MemoryMB,
		Tags:          req.Tags,
		Status:        domain.NodeStatusIdle,
		RegisteredAt:  time.Now(),
		LastHeartbeat: time.Now(),
	}
	c.nodes[node.ID] = node
	go c.persistNode(node)
	logger.Info("node registered", map[string]interface{}{
		"node_id": node.ID, "hostname": node.Hostname, "os": node.OS,
		"cpus": node.CPUCores, "tags": node.Tags,
	})
	return node
}

// Heartbeat updates a node's last heartbeat time
func (c *CoordinatorService) Heartbeat(req domain.HeartbeatRequest) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	node, ok := c.nodes[req.NodeID]
	if !ok {
		return fmt.Errorf("node %s not found", req.NodeID)
	}
	node.LastHeartbeat = time.Now()
	if node.Status == domain.NodeStatusOffline {
		node.Status = domain.NodeStatusIdle
		logger.Info("node back online", map[string]interface{}{"node_id": req.NodeID})
	}
	return nil
}

// ListNodes returns all nodes
func (c *CoordinatorService) ListNodes() []*domain.Node {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]*domain.Node, 0, len(c.nodes))
	for _, n := range c.nodes {
		out = append(out, n)
	}
	return out
}

func (c *CoordinatorService) dispatchLoop(ctx context.Context) {
	ticker := time.NewTicker(DispatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.mu.Lock()
			if len(c.queue) > 0 {
				idleNodes := make([]*domain.Node, 0)
				for _, n := range c.nodes {
					if n.Status == domain.NodeStatusIdle {
						idleNodes = append(idleNodes, n)
					}
				}
				remaining := make([]*domain.Job, 0)
				for _, job := range c.queue {
					node := c.matcher.Match(idleNodes, job)
					if node == nil {
						remaining = append(remaining, job)
						continue
					}
					now := time.Now()
					job.Status = domain.JobStatusRunning
					job.NodeID = node.ID
					job.StartedAt = &now
					node.Status = domain.NodeStatusBusy
					node.CurrentJobID = job.ID
					idleNodes = removeNode(idleNodes, node.ID)
					logger.Info("job dispatched", map[string]interface{}{
						"job_id": job.ID, "node_id": node.ID, "node_os": node.OS,
					})
					go c.persist(job)
					go c.persistNode(node)
				}
				c.queue = remaining
			}
			// Refresh node and queue metrics on every tick
			idle, busy, offline := 0, 0, 0
			for _, n := range c.nodes {
				switch n.Status {
				case domain.NodeStatusIdle:
					idle++
				case domain.NodeStatusBusy:
					busy++
				case domain.NodeStatusOffline:
					offline++
				}
			}
			metrics.NodesByStatus.WithLabelValues("idle").Set(float64(idle))
			metrics.NodesByStatus.WithLabelValues("busy").Set(float64(busy))
			metrics.NodesByStatus.WithLabelValues("offline").Set(float64(offline))
			metrics.QueueDepth.Set(float64(len(c.queue)))
			c.mu.Unlock()
		}
	}
}

func (c *CoordinatorService) heartbeatWatcher(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.mu.Lock()
			now := time.Now()
			for _, node := range c.nodes {
				if node.Status == domain.NodeStatusOffline {
					continue
				}
				if time.Since(node.LastHeartbeat) <= HeartbeatTimeout {
					continue
				}
				logger.Warn("node timed out", map[string]interface{}{"node_id": node.ID, "hostname": node.Hostname})
				if node.CurrentJobID != "" {
					if job, ok := c.jobs[node.CurrentJobID]; ok {
						if job.RetryCount < job.MaxRetries {
							job.RetryCount++
							job.Status = domain.JobStatusRetrying
							job.NodeID = ""
							job.StartedAt = nil
							job.FinishedAt = nil
							c.queue = append(c.queue, job)
							logger.Info("job requeued after node timeout", map[string]interface{}{"job_id": job.ID, "retry": job.RetryCount})
							go c.persist(job)
						} else {
							job.FinishedAt = &now
							job.Status = domain.JobStatusFailed
							job.Error = "node went offline; max retries exhausted"
							metrics.JobsTerminated.WithLabelValues("failed").Inc()
							go c.persist(job)
						}
					}
				}
				node.Status = domain.NodeStatusOffline
				node.CurrentJobID = ""
				go c.persistNode(node)
			}
			c.mu.Unlock()
		}
	}
}

// Stats returns current system statistics
func (c *CoordinatorService) Stats() map[string]interface{} {
	c.mu.RLock()
	defer c.mu.RUnlock()
	idle, busy, offline := 0, 0, 0
	for _, n := range c.nodes {
		switch n.Status {
		case domain.NodeStatusIdle:
			idle++
		case domain.NodeStatusBusy:
			busy++
		case domain.NodeStatusOffline:
			offline++
		}
	}
	pending, running, done, failed := 0, 0, 0, 0
	for _, j := range c.jobs {
		switch j.Status {
		case domain.JobStatusPending, domain.JobStatusRetrying:
			pending++
		case domain.JobStatusRunning:
			running++
		case domain.JobStatusCompleted:
			done++
		case domain.JobStatusFailed:
			failed++
		}
	}
	used, unused := 0, 0
	for _, t := range c.tokens {
		if t.UsedAt != nil {
			used++
		} else {
			unused++
		}
	}
	return map[string]interface{}{
		"nodes":  map[string]int{"idle": idle, "busy": busy, "offline": offline},
		"jobs":   map[string]int{"pending": pending, "running": running, "completed": done, "failed": failed},
		"queue":  len(c.queue),
		"tokens": map[string]int{"unused": unused, "used": used},
	}
}

func (c *CoordinatorService) persist(job *domain.Job) {
	if err := c.db.Set(keyPrefixJob+job.ID, job); err != nil {
		logger.Error("persist job failed", map[string]interface{}{"job_id": job.ID, "error": err.Error()})
	}
}

func (c *CoordinatorService) persistNode(node *domain.Node) {
	if err := c.db.Set(keyPrefixNode+node.ID, node); err != nil {
		logger.Error("persist node failed", map[string]interface{}{"node_id": node.ID, "error": err.Error()})
	}
}

func (c *CoordinatorService) persistToken(tok *domain.Token) {
	if err := c.db.Set(keyPrefixToken+tok.ID, tok); err != nil {
		logger.Error("persist token failed", map[string]interface{}{"token_id": tok.ID, "error": err.Error()})
	}
}

func removeNode(nodes []*domain.Node, id string) []*domain.Node {
	out := make([]*domain.Node, 0, len(nodes))
	for _, n := range nodes {
		if n.ID != id {
			out = append(out, n)
		}
	}
	return out
}

func newID(prefix string) string {
	b := make([]byte, 6)
	rand.Read(b)
	return fmt.Sprintf("%s-%x", prefix, b)
}
