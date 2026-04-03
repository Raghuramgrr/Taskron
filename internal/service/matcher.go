// Package service contains the matcher service for capability-based job-to-node routing.
//
// A job can declare requirements:
//   - min_cpu_cores: int
//   - min_memory_mb: int
//   - os: "linux" | "darwin" | "windows"
//   - tags: []string  — node must have ALL listed tags
//
// The matcher scores every idle node and picks the best fit,
// preferring nodes that most closely match without over-provisioning.
package service

import (
	"github.com/taskron/internal/domain"
)

// MatcherService handles job-to-node matching logic
type MatcherService struct{}

// NewMatcherService creates a new matcher service
func NewMatcherService() *MatcherService {
	return &MatcherService{}
}

// Match returns the best idle node for the given job requirements,
// or nil if no suitable node is available.
func (m *MatcherService) Match(nodes []*domain.Node, job *domain.Job) *domain.Node {
	var best *domain.Node
	bestScore := -1

	for _, n := range nodes {
		if n.Status != domain.NodeStatusIdle {
			continue
		}
		if !m.satisfies(n, job) {
			continue
		}
		s := m.score(n, job)
		if best == nil || s > bestScore {
			best = n
			bestScore = s
		}
	}
	return best
}

// satisfies returns true if the node meets all hard requirements
func (m *MatcherService) satisfies(n *domain.Node, job *domain.Job) bool {
	if job.Requirements == nil {
		return true
	}
	req := job.Requirements

	if req.MinCPUCores > 0 && n.CPUCores < req.MinCPUCores {
		return false
	}
	if req.MinMemoryMB > 0 && n.MemoryMB < req.MinMemoryMB {
		return false
	}
	if req.OS != "" && n.OS != req.OS {
		return false
	}
	for _, required := range req.Tags {
		if !m.hasTag(n, required) {
			return false
		}
	}
	return true
}

// score gives a preference rating — higher = better fit
// We prefer nodes that have enough resources but not a huge surplus,
// so we don't waste a 32-core machine on a trivial job.
func (m *MatcherService) score(n *domain.Node, job *domain.Job) int {
	s := 0
	if job.Requirements == nil {
		return n.CPUCores // if no requirement, prefer beefier nodes
	}

	req := job.Requirements

	// Prefer nodes closer to the minimum CPU requirement (less waste)
	if req.MinCPUCores > 0 {
		surplus := n.CPUCores - req.MinCPUCores
		s += max(0, 100-surplus*5)
	} else {
		s += n.CPUCores
	}

	// Prefer nodes closer to the minimum memory requirement
	if req.MinMemoryMB > 0 {
		surplusMB := n.MemoryMB - req.MinMemoryMB
		s += max(0, 50-surplusMB/512)
	}

	// Bonus for exact OS match (already enforced, but reward it)
	if req.OS != "" && n.OS == req.OS {
		s += 20
	}

	// Bonus for matching tags beyond the required set
	for _, t := range req.Tags {
		if m.hasTag(n, t) {
			s += 10
		}
	}

	return s
}

func (m *MatcherService) hasTag(n *domain.Node, tag string) bool {
	for _, t := range n.Tags {
		if t == tag {
			return true
		}
	}
	return false
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}