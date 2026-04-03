package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/taskron/internal/domain"
	"github.com/taskron/pkg/logger"
)

// Worker polls the coordinator for assigned jobs and executes them
type Worker struct {
	nodeID         string
	coordinatorURL string
	client         *http.Client
	pollInterval   time.Duration
	hbInterval     time.Duration
}

func New(coordinatorURL string) *Worker {
	return &Worker{
		coordinatorURL: coordinatorURL,
		client:         &http.Client{Timeout: 10 * time.Second},
		pollInterval:   3 * time.Second,
		hbInterval:     5 * time.Second,
	}
}

// Start registers this machine, then begins heartbeat + poll loops.
// Both loops stop when ctx is cancelled.
func (w *Worker) Start(ctx context.Context) error {
	node, err := w.register()
	if err != nil {
		return fmt.Errorf("registration failed: %w", err)
	}
	w.nodeID = node.ID
	logger.Info("worker started", map[string]interface{}{
		"node_id": w.nodeID, "coordinator": w.coordinatorURL,
	})

	go w.heartbeatLoop(ctx)
	go w.pollLoop(ctx)
	return nil
}

func (w *Worker) register() (*domain.Node, error) {
	hostname, _ := os.Hostname()
	req := domain.NodeRegisterRequest{
		Hostname: hostname,
		OS:       runtime.GOOS,
		CPUCores: runtime.NumCPU(),
		MemoryMB: 0, // extend later via /proc/meminfo
		Tags:     []string{"taskron-worker"},
	}
	body, _ := json.Marshal(req)
	resp, err := w.client.Post(w.coordinatorURL+"/nodes/register", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var apiResp struct {
		Success bool        `json:"success"`
		Data    domain.Node `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		return nil, err
	}
	return &apiResp.Data, nil
}

func (w *Worker) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(w.hbInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			body, _ := json.Marshal(domain.HeartbeatRequest{
				NodeID: w.nodeID,
				Status: domain.NodeStatusIdle,
			})
			resp, err := w.client.Post(w.coordinatorURL+"/nodes/heartbeat", "application/json", bytes.NewReader(body))
			if err != nil {
				logger.Warn("heartbeat failed", map[string]interface{}{"error": err.Error()})
				continue
			}
			resp.Body.Close()
		}
	}
}

// pollLoop checks if this node has a job assigned to it
func (w *Worker) pollLoop(ctx context.Context) {
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			resp, err := w.client.Get(fmt.Sprintf("%s/nodes/%s/job", w.coordinatorURL, w.nodeID))
			if err != nil {
				logger.Warn("poll error", map[string]interface{}{"error": err.Error()})
				continue
			}

			var apiResp struct {
				Success bool        `json:"success"`
				Data    *domain.Job `json:"data"`
			}
			json.NewDecoder(resp.Body).Decode(&apiResp)
			resp.Body.Close()

			if apiResp.Data == nil || apiResp.Data.ID == "" {
				continue // no job assigned
			}

			w.executeJob(apiResp.Data)
		}
	}
}

func (w *Worker) executeJob(job *domain.Job) {
	logger.Info("executing job", map[string]interface{}{
		"job_id": job.ID, "command": job.Command,
	})

	timeout := time.Duration(job.TimeoutSecs) * time.Second
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, job.Command, job.Args...)

	// Inject custom env vars on top of current environment
	cmd.Env = os.Environ()
	for k, v := range job.Env {
		cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", k, v))
	}

	out, err := cmd.CombinedOutput()

	result := domain.JobResultRequest{
		NodeID: w.nodeID,
		JobID:  job.ID,
		Output: string(out),
	}
	if err != nil {
		result.Error = err.Error()
		result.ExitCode = 1
		if cmd.ProcessState != nil {
			result.ExitCode = cmd.ProcessState.ExitCode()
		}
	}

	body, _ := json.Marshal(result)
	resp, postErr := w.client.Post(w.coordinatorURL+"/jobs/"+job.ID+"/result", "application/json", bytes.NewReader(body))
	if postErr != nil {
		logger.Error("failed to report result", map[string]interface{}{"error": postErr.Error()})
		return
	}
	resp.Body.Close()
	logger.Info("job result reported", map[string]interface{}{"job_id": job.ID, "exit_code": result.ExitCode})
}
