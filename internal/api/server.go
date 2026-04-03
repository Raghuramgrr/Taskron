package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/taskron/internal/domain"
	"github.com/taskron/internal/usecase"
	"github.com/taskron/pkg/logger"
)

type Server struct {
	adminKey string
	jobUC    *usecase.JobUseCase
	nodeUC   *usecase.NodeUseCase
	tokenUC  *usecase.TokenUseCase
	healthUC *usecase.HealthUseCase
	mux      *http.ServeMux
}

// NewServer creates and initializes the HTTP server.
// adminKey is the secret required to call admin endpoints (e.g. token generation).
func NewServer(adminKey string, jobUC *usecase.JobUseCase, nodeUC *usecase.NodeUseCase, tokenUC *usecase.TokenUseCase, healthUC *usecase.HealthUseCase) *Server {
	s := &Server{
		adminKey: adminKey,
		jobUC:    jobUC,
		nodeUC:   nodeUC,
		tokenUC:  tokenUC,
		healthUC: healthUC,
		mux:      http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	logger.Debug("request", map[string]interface{}{
		"method": r.Method, "path": r.URL.Path,
	})
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	// Observability (public)
	s.mux.HandleFunc("/health", s.handleHealth)
	s.mux.Handle("/metrics", promhttp.Handler())

	// OpenAPI spec (public)
	s.mux.HandleFunc("/openapi.yaml", s.handleOpenAPISpec)

	// Jobs — POST requires a valid single-use token
	s.mux.HandleFunc("/jobs", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			s.handleSubmitJob(w, r)
		case http.MethodGet:
			s.handleListJobs(w, r)
		default:
			writeError(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	s.mux.HandleFunc("/jobs/", func(w http.ResponseWriter, r *http.Request) {
		// /jobs/{id}          GET
		// /jobs/{id}/result   POST
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) == 2 && r.Method == http.MethodGet {
			s.handleGetJob(w, r, parts[1])
			return
		}
		if len(parts) == 3 && parts[2] == "result" && r.Method == http.MethodPost {
			s.handleJobResult(w, r, parts[1])
			return
		}
		writeError(w, "not found", http.StatusNotFound)
	})

	// Admin — token management, protected by admin key
	s.mux.HandleFunc("/admin/tokens", func(w http.ResponseWriter, r *http.Request) {
		if !s.requireAdmin(w, r) {
			return
		}
		switch r.Method {
		case http.MethodPost:
			s.handleGenerateToken(w, r)
		case http.MethodGet:
			s.handleListTokens(w, r)
		default:
			writeError(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	// Nodes (internal — called by worker processes)
	s.mux.HandleFunc("/nodes/register", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.handleRegisterNode(w, r)
	})
	s.mux.HandleFunc("/nodes/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.handleHeartbeat(w, r)
	})
	s.mux.HandleFunc("/nodes", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.handleListNodes(w, r)
	})
	s.mux.HandleFunc("/nodes/", func(w http.ResponseWriter, r *http.Request) {
		// /nodes/{id}/job  GET  — worker polls for its assigned job
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) == 3 && parts[2] == "job" && r.Method == http.MethodGet {
			s.handleGetNodeJob(w, r, parts[1])
			return
		}
		writeError(w, "not found", http.StatusNotFound)
	})
}

// --- Auth helpers ---

// requireAdmin checks for a valid admin key in the Authorization header.
// Returns false and writes a 401 if the check fails.
func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if bearerToken(r) != s.adminKey {
		writeError(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

// bearerToken extracts the token from "Authorization: Bearer <token>"
func bearerToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return ""
	}
	return strings.TrimPrefix(auth, "Bearer ")
}

// queryInt parses an integer query param, returning defaultVal on missing or invalid input.
func queryInt(r *http.Request, key string, defaultVal int) int {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return defaultVal
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 0 {
		return defaultVal
	}
	return v
}

// --- Handlers ---

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, domain.APIResponse{
		Success: true,
		Data:    s.healthUC.GetStats(),
	}, http.StatusOK)
}

func (s *Server) handleOpenAPISpec(w http.ResponseWriter, _ *http.Request) {
	data, err := os.ReadFile("openapi.yaml")
	if err != nil {
		writeError(w, "spec not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

func (s *Server) handleGenerateToken(w http.ResponseWriter, _ *http.Request) {
	tok := s.tokenUC.GenerateToken()
	writeJSON(w, domain.APIResponse{Success: true, Data: tok}, http.StatusCreated)
}

func (s *Server) handleListTokens(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, domain.APIResponse{Success: true, Data: s.tokenUC.ListTokens()}, http.StatusOK)
}

func (s *Server) handleSubmitJob(w http.ResponseWriter, r *http.Request) {
	tokenID := bearerToken(r)
	if tokenID == "" {
		writeError(w, "missing token: provide a single-use token via Authorization: Bearer <token>", http.StatusUnauthorized)
		return
	}

	var req domain.JobSubmitRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, "invalid request body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if req.Command == "" {
		writeError(w, "command is required", http.StatusBadRequest)
		return
	}

	job, err := s.jobUC.SubmitJob(tokenID, req)
	if err != nil {
		writeError(w, err.Error(), http.StatusUnauthorized)
		return
	}
	writeJSON(w, domain.APIResponse{Success: true, Data: job}, http.StatusCreated)
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	jobs := s.jobUC.ListJobs()

	// Sort newest first
	sort.Slice(jobs, func(i, j int) bool {
		return jobs[i].CreatedAt.After(jobs[j].CreatedAt)
	})

	total := len(jobs)
	offset := queryInt(r, "offset", 0)
	limit := queryInt(r, "limit", 50)
	if limit > 1000 {
		limit = 1000
	}

	start := offset
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}

	writeJSON(w, domain.APIResponse{
		Success: true,
		Data: map[string]interface{}{
			"items":  jobs[start:end],
			"total":  total,
			"offset": offset,
			"limit":  limit,
		},
	}, http.StatusOK)
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request, id string) {
	job, ok := s.jobUC.GetJob(id)
	if !ok {
		writeError(w, fmt.Sprintf("job %s not found", id), http.StatusNotFound)
		return
	}
	writeJSON(w, domain.APIResponse{Success: true, Data: job}, http.StatusOK)
}

func (s *Server) handleJobResult(w http.ResponseWriter, r *http.Request, jobID string) {
	var req domain.JobResultRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, "invalid body: "+err.Error(), http.StatusBadRequest)
		return
	}
	req.JobID = jobID
	if err := s.jobUC.CompleteJob(req); err != nil {
		writeError(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, domain.APIResponse{Success: true}, http.StatusOK)
}

func (s *Server) handleRegisterNode(w http.ResponseWriter, r *http.Request) {
	var req domain.NodeRegisterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, "invalid body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if req.Hostname == "" {
		writeError(w, "hostname is required", http.StatusBadRequest)
		return
	}
	node := s.nodeUC.RegisterNode(req)
	writeJSON(w, domain.APIResponse{Success: true, Data: node}, http.StatusCreated)
}

func (s *Server) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	var req domain.HeartbeatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, "invalid body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.nodeUC.Heartbeat(req); err != nil {
		writeError(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, domain.APIResponse{Success: true}, http.StatusOK)
}

func (s *Server) handleListNodes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, domain.APIResponse{Success: true, Data: s.nodeUC.ListNodes()}, http.StatusOK)
}

func (s *Server) handleGetNodeJob(w http.ResponseWriter, r *http.Request, nodeID string) {
	job := s.nodeUC.GetNodeJob(nodeID)
	writeJSON(w, domain.APIResponse{Success: true, Data: job}, http.StatusOK)
}

// --- Helpers ---

func writeJSON(w http.ResponseWriter, v interface{}, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, msg string, status int) {
	writeJSON(w, domain.APIResponse{Success: false, Error: msg}, status)
}
