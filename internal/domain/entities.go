package domain

import "time"

// JobStatus represents the lifecycle state of a job
type JobStatus string

const (
	JobStatusPending   JobStatus = "pending"
	JobStatusRunning   JobStatus = "running"
	JobStatusCompleted JobStatus = "completed"
	JobStatusFailed    JobStatus = "failed"
	JobStatusRetrying  JobStatus = "retrying"
)

// NodeStatus represents the availability state of a worker node
type NodeStatus string

const (
	NodeStatusIdle       NodeStatus = "idle"
	NodeStatusBusy       NodeStatus = "busy"
	NodeStatusOffline    NodeStatus = "offline"
	NodeStatusDraining   NodeStatus = "draining"
)

// NodeRequirements constrains which nodes can run a job
type NodeRequirements struct {
	MinCPUCores int      `json:"min_cpu_cores,omitempty"`
	MinMemoryMB int      `json:"min_memory_mb,omitempty"`
	OS          string   `json:"os,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

// Job is the unit of work submitted to the system
type Job struct {
	ID           string            `json:"id"`
	Command      string            `json:"command"`
	Args         []string          `json:"args"`
	Env          map[string]string `json:"env,omitempty"`
	Requirements *NodeRequirements `json:"requirements,omitempty"`
	TimeoutSecs  int               `json:"timeout_secs"`
	MaxRetries   int               `json:"max_retries"`
	RetryCount   int               `json:"retry_count"`
	Status       JobStatus         `json:"status"`
	NodeID       string            `json:"node_id,omitempty"`
	Output       string            `json:"output,omitempty"`
	Error        string            `json:"error,omitempty"`
	CreatedAt    time.Time         `json:"created_at"`
	StartedAt    *time.Time        `json:"started_at,omitempty"`
	FinishedAt   *time.Time        `json:"finished_at,omitempty"`
}

// Node represents a registered worker in the pool
type Node struct {
	ID            string    `json:"id"`
	Hostname      string    `json:"hostname"`
	OS            string    `json:"os"`
	CPUCores      int       `json:"cpu_cores"`
	MemoryMB      int       `json:"memory_mb"`
	Tags          []string  `json:"tags,omitempty"`
	Status        NodeStatus `json:"status"`
	CurrentJobID  string    `json:"current_job_id,omitempty"`
	RegisteredAt  time.Time `json:"registered_at"`
	LastHeartbeat time.Time `json:"last_heartbeat"`
}

// --- Request/Response DTOs ---

// JobSubmitRequest is the payload for POST /jobs
type JobSubmitRequest struct {
	Command      string            `json:"command"`
	Args         []string          `json:"args"`
	Env          map[string]string `json:"env,omitempty"`
	Requirements *NodeRequirements `json:"requirements,omitempty"`
	TimeoutSecs  int               `json:"timeout_secs"`
	MaxRetries   int               `json:"max_retries"`
}

// NodeRegisterRequest is the payload for POST /nodes/register
type NodeRegisterRequest struct {
	Hostname string   `json:"hostname"`
	OS       string   `json:"os"`
	CPUCores int      `json:"cpu_cores"`
	MemoryMB int      `json:"memory_mb"`
	Tags     []string `json:"tags,omitempty"`
}

// HeartbeatRequest is sent by nodes every N seconds
type HeartbeatRequest struct {
	NodeID string    `json:"node_id"`
	Status NodeStatus `json:"status"`
}

// JobResultRequest is sent by a node when a job finishes
type JobResultRequest struct {
	NodeID   string `json:"node_id"`
	JobID    string `json:"job_id"`
	Output   string `json:"output"`
	Error    string `json:"error"`
	ExitCode int    `json:"exit_code"`
}

// Token is a single-use credential required to submit a job
type Token struct {
	ID        string     `json:"id"`
	CreatedAt time.Time  `json:"created_at"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	JobID     string     `json:"job_id,omitempty"`
}

// APIResponse is the standard envelope for all responses
type APIResponse struct {
	Success bool        `json:"success"`
	Data    interface{} `json:"data,omitempty"`
	Error   string      `json:"error,omitempty"`
}