package usecase

import (
	"github.com/taskron/internal/domain"
	"github.com/taskron/internal/service"
)

// JobUseCase handles job-related business logic
type JobUseCase struct {
	coordinator *service.CoordinatorService
}

// NewJobUseCase creates a new job usecase
func NewJobUseCase(coordinator *service.CoordinatorService) *JobUseCase {
	return &JobUseCase{coordinator: coordinator}
}

// SubmitJob validates the token and submits a new job
func (u *JobUseCase) SubmitJob(tokenID string, req domain.JobSubmitRequest) (*domain.Job, error) {
	return u.coordinator.SubmitJob(tokenID, req)
}

// GetJob retrieves a job by ID
func (u *JobUseCase) GetJob(id string) (*domain.Job, bool) {
	return u.coordinator.GetJob(id)
}

// ListJobs retrieves all jobs
func (u *JobUseCase) ListJobs() []*domain.Job {
	return u.coordinator.ListJobs()
}

// CompleteJob marks a job as complete or queues for retry
func (u *JobUseCase) CompleteJob(req domain.JobResultRequest) error {
	return u.coordinator.CompleteJob(req)
}

// --- NodeUseCase ---

// NodeUseCase handles node-related business logic
type NodeUseCase struct {
	coordinator *service.CoordinatorService
}

// NewNodeUseCase creates a new node usecase
func NewNodeUseCase(coordinator *service.CoordinatorService) *NodeUseCase {
	return &NodeUseCase{coordinator: coordinator}
}

// RegisterNode registers a new worker node
func (u *NodeUseCase) RegisterNode(req domain.NodeRegisterRequest) *domain.Node {
	return u.coordinator.RegisterNode(req)
}

// Heartbeat updates a node's heartbeat
func (u *NodeUseCase) Heartbeat(req domain.HeartbeatRequest) error {
	return u.coordinator.Heartbeat(req)
}

// ListNodes retrieves all nodes
func (u *NodeUseCase) ListNodes() []*domain.Node {
	return u.coordinator.ListNodes()
}

// GetNodeJob retrieves the current job assigned to a node
func (u *NodeUseCase) GetNodeJob(nodeID string) *domain.Job {
	jobs := u.coordinator.ListJobs()
	for _, j := range jobs {
		if j.NodeID == nodeID && j.Status == domain.JobStatusRunning {
			return j
		}
	}
	return nil
}

// --- TokenUseCase ---

// TokenUseCase handles token lifecycle
type TokenUseCase struct {
	coordinator *service.CoordinatorService
}

// NewTokenUseCase creates a new token usecase
func NewTokenUseCase(coordinator *service.CoordinatorService) *TokenUseCase {
	return &TokenUseCase{coordinator: coordinator}
}

// GenerateToken creates a new single-use token
func (u *TokenUseCase) GenerateToken() *domain.Token {
	return u.coordinator.GenerateToken()
}

// ListTokens returns all tokens with their status
func (u *TokenUseCase) ListTokens() []*domain.Token {
	return u.coordinator.ListTokens()
}

// --- HealthUseCase ---

// HealthUseCase handles system health and status
type HealthUseCase struct {
	coordinator *service.CoordinatorService
}

// NewHealthUseCase creates a new health usecase
func NewHealthUseCase(coordinator *service.CoordinatorService) *HealthUseCase {
	return &HealthUseCase{coordinator: coordinator}
}

// GetStats returns system statistics
func (u *HealthUseCase) GetStats() map[string]interface{} {
	return u.coordinator.Stats()
}
