package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/taskron/internal/api"
	"github.com/taskron/internal/domain"
	"github.com/taskron/internal/service"
	"github.com/taskron/internal/usecase"
)

const testAdminKey = "test-admin-key"

func newTestServer(t *testing.T) *api.Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	coord, err := service.NewCoordinatorService(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("NewCoordinatorService: %v", err)
	}
	return api.NewServer(
		testAdminKey,
		usecase.NewJobUseCase(coord),
		usecase.NewNodeUseCase(coord),
		usecase.NewTokenUseCase(coord),
		usecase.NewHealthUseCase(coord),
	)
}

func do(t *testing.T, srv *api.Server, method, path, body, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	var bodyReader *bytes.Reader
	if body != "" {
		bodyReader = bytes.NewReader([]byte(body))
	} else {
		bodyReader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, bodyReader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	return w
}

func decodeResponse(t *testing.T, w *httptest.ResponseRecorder) domain.APIResponse {
	t.Helper()
	var resp domain.APIResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return resp
}

// --- Health ---

func TestHealth_ReturnsOK(t *testing.T) {
	srv := newTestServer(t)
	w := do(t, srv, http.MethodGet, "/health", "", "")
	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
	resp := decodeResponse(t, w)
	if !resp.Success {
		t.Errorf("expected success=true")
	}
}

// --- Token generation ---

func TestGenerateToken_NoAdminKey_Returns401(t *testing.T) {
	srv := newTestServer(t)
	w := do(t, srv, http.MethodPost, "/admin/tokens", "", "")
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestGenerateToken_WrongAdminKey_Returns401(t *testing.T) {
	srv := newTestServer(t)
	w := do(t, srv, http.MethodPost, "/admin/tokens", "", "wrong-key")
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestGenerateToken_Success(t *testing.T) {
	srv := newTestServer(t)
	w := do(t, srv, http.MethodPost, "/admin/tokens", "", testAdminKey)
	if w.Code != http.StatusCreated {
		t.Errorf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	resp := decodeResponse(t, w)
	if !resp.Success {
		t.Fatal("expected success=true")
	}
	data, _ := json.Marshal(resp.Data)
	var tok domain.Token
	json.Unmarshal(data, &tok)
	if !strings.HasPrefix(tok.ID, "tkn-") {
		t.Errorf("expected token ID to start with tkn-, got %q", tok.ID)
	}
}

// --- Job submission ---

func TestSubmitJob_MissingToken_Returns401(t *testing.T) {
	srv := newTestServer(t)
	w := do(t, srv, http.MethodPost, "/jobs", `{"command":"echo"}`, "")
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestSubmitJob_InvalidToken_Returns401(t *testing.T) {
	srv := newTestServer(t)
	w := do(t, srv, http.MethodPost, "/jobs", `{"command":"echo"}`, "tkn-doesnotexist")
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestSubmitJob_MissingCommand_Returns400(t *testing.T) {
	srv := newTestServer(t)
	// Get a valid token first
	tw := do(t, srv, http.MethodPost, "/admin/tokens", "", testAdminKey)
	var tokenResp domain.APIResponse
	json.NewDecoder(tw.Body).Decode(&tokenResp)
	data, _ := json.Marshal(tokenResp.Data)
	var tok domain.Token
	json.Unmarshal(data, &tok)

	w := do(t, srv, http.MethodPost, "/jobs", `{}`, tok.ID)
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

func TestSubmitJob_Success(t *testing.T) {
	srv := newTestServer(t)

	// Generate token
	tw := do(t, srv, http.MethodPost, "/admin/tokens", "", testAdminKey)
	var tokenResp domain.APIResponse
	json.NewDecoder(tw.Body).Decode(&tokenResp)
	data, _ := json.Marshal(tokenResp.Data)
	var tok domain.Token
	json.Unmarshal(data, &tok)

	// Submit job
	w := do(t, srv, http.MethodPost, "/jobs", `{"command":"echo","args":["hi"]}`, tok.ID)
	if w.Code != http.StatusCreated {
		t.Errorf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	resp := decodeResponse(t, w)
	if !resp.Success {
		t.Fatalf("expected success=true, got error: %s", resp.Error)
	}
}

func TestSubmitJob_TokenAlreadyUsed_Returns401(t *testing.T) {
	srv := newTestServer(t)

	// Generate token
	tw := do(t, srv, http.MethodPost, "/admin/tokens", "", testAdminKey)
	var tokenResp domain.APIResponse
	json.NewDecoder(tw.Body).Decode(&tokenResp)
	data, _ := json.Marshal(tokenResp.Data)
	var tok domain.Token
	json.Unmarshal(data, &tok)

	// Use it once (success)
	do(t, srv, http.MethodPost, "/jobs", `{"command":"echo"}`, tok.ID)

	// Use it again (should fail)
	w := do(t, srv, http.MethodPost, "/jobs", `{"command":"echo"}`, tok.ID)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 on second use, got %d", w.Code)
	}
	resp := decodeResponse(t, w)
	if !strings.Contains(resp.Error, "already used") {
		t.Errorf("expected 'already used' in error, got %q", resp.Error)
	}
}

// --- List jobs ---

func TestListJobs_EmptyReturnsPagedResult(t *testing.T) {
	srv := newTestServer(t)
	w := do(t, srv, http.MethodGet, "/jobs", "", "")
	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
	resp := decodeResponse(t, w)
	if !resp.Success {
		t.Fatal("expected success=true")
	}
	// Data should be a paged result object
	dataMap, ok := resp.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("expected data to be an object, got %T", resp.Data)
	}
	if _, ok := dataMap["items"]; !ok {
		t.Error("expected 'items' key in response")
	}
	if _, ok := dataMap["total"]; !ok {
		t.Error("expected 'total' key in response")
	}
}

// --- List tokens (admin) ---

func TestListTokens_NoAdminKey_Returns401(t *testing.T) {
	srv := newTestServer(t)
	w := do(t, srv, http.MethodGet, "/admin/tokens", "", "")
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestListTokens_Success(t *testing.T) {
	srv := newTestServer(t)
	do(t, srv, http.MethodPost, "/admin/tokens", "", testAdminKey) // create one

	w := do(t, srv, http.MethodGet, "/admin/tokens", "", testAdminKey)
	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
}
