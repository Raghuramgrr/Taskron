package service

import (
	"testing"

	"github.com/taskron/internal/domain"
)

func idleNode(id string, cpus, memMB int, os string, tags ...string) *domain.Node {
	return &domain.Node{
		ID:       id,
		Status:   domain.NodeStatusIdle,
		CPUCores: cpus,
		MemoryMB: memMB,
		OS:       os,
		Tags:     tags,
	}
}

func TestMatch_NoRequirements_PicksAnyIdleNode(t *testing.T) {
	m := NewMatcherService()
	nodes := []*domain.Node{idleNode("n1", 4, 8192, "linux")}
	got := m.Match(nodes, &domain.Job{})
	if got == nil {
		t.Fatal("expected a match, got nil")
	}
	if got.ID != "n1" {
		t.Errorf("expected n1, got %s", got.ID)
	}
}

func TestMatch_NoIdleNodes_ReturnsNil(t *testing.T) {
	m := NewMatcherService()
	busy := &domain.Node{ID: "n1", Status: domain.NodeStatusBusy}
	got := m.Match([]*domain.Node{busy}, &domain.Job{})
	if got != nil {
		t.Errorf("expected nil, got %s", got.ID)
	}
}

func TestMatch_EmptyPool_ReturnsNil(t *testing.T) {
	m := NewMatcherService()
	if got := m.Match(nil, &domain.Job{}); got != nil {
		t.Errorf("expected nil, got %s", got.ID)
	}
}

func TestMatch_CPURequirement_FiltersInsufficientNodes(t *testing.T) {
	m := NewMatcherService()
	nodes := []*domain.Node{
		idleNode("small", 2, 8192, "linux"),
		idleNode("large", 8, 8192, "linux"),
	}
	job := &domain.Job{Requirements: &domain.NodeRequirements{MinCPUCores: 4}}
	got := m.Match(nodes, job)
	if got == nil {
		t.Fatal("expected a match, got nil")
	}
	if got.ID != "large" {
		t.Errorf("expected large, got %s", got.ID)
	}
}

func TestMatch_MemoryRequirement_FiltersInsufficientNodes(t *testing.T) {
	m := NewMatcherService()
	nodes := []*domain.Node{
		idleNode("low-mem", 8, 1024, "linux"),
		idleNode("high-mem", 8, 16384, "linux"),
	}
	job := &domain.Job{Requirements: &domain.NodeRequirements{MinMemoryMB: 8192}}
	got := m.Match(nodes, job)
	if got == nil {
		t.Fatal("expected a match, got nil")
	}
	if got.ID != "high-mem" {
		t.Errorf("expected high-mem, got %s", got.ID)
	}
}

func TestMatch_OSRequirement_FiltersWrongOS(t *testing.T) {
	m := NewMatcherService()
	nodes := []*domain.Node{
		idleNode("win", 4, 8192, "windows"),
		idleNode("lx", 4, 8192, "linux"),
	}
	job := &domain.Job{Requirements: &domain.NodeRequirements{OS: "linux"}}
	got := m.Match(nodes, job)
	if got == nil {
		t.Fatal("expected a match, got nil")
	}
	if got.ID != "lx" {
		t.Errorf("expected lx, got %s", got.ID)
	}
}

func TestMatch_TagRequirement_NodeMustHaveAllTags(t *testing.T) {
	m := NewMatcherService()
	nodes := []*domain.Node{
		idleNode("partial", 4, 8192, "linux", "gpu"),
		idleNode("full", 4, 8192, "linux", "gpu", "fast-disk"),
	}
	job := &domain.Job{Requirements: &domain.NodeRequirements{Tags: []string{"gpu", "fast-disk"}}}
	got := m.Match(nodes, job)
	if got == nil {
		t.Fatal("expected a match, got nil")
	}
	if got.ID != "full" {
		t.Errorf("expected full, got %s", got.ID)
	}
}

func TestMatch_NoSatisfyingNode_ReturnsNil(t *testing.T) {
	m := NewMatcherService()
	nodes := []*domain.Node{idleNode("n1", 2, 8192, "linux")}
	job := &domain.Job{Requirements: &domain.NodeRequirements{MinCPUCores: 16}}
	if got := m.Match(nodes, job); got != nil {
		t.Errorf("expected nil, got %s", got.ID)
	}
}

func TestMatch_ScorePrefersTighterFit(t *testing.T) {
	m := NewMatcherService()
	// job wants 4 CPUs — the 4-core node is a tighter fit than the 32-core one
	nodes := []*domain.Node{
		idleNode("beefy", 32, 65536, "linux"),
		idleNode("fit", 4, 8192, "linux"),
	}
	job := &domain.Job{Requirements: &domain.NodeRequirements{MinCPUCores: 4}}
	got := m.Match(nodes, job)
	if got == nil {
		t.Fatal("expected a match, got nil")
	}
	if got.ID != "fit" {
		t.Errorf("expected fit (tighter match), got %s", got.ID)
	}
}
