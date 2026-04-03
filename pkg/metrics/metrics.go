package metrics

import "github.com/prometheus/client_golang/prometheus"

var (
	// JobsSubmitted counts every job accepted by the coordinator.
	JobsSubmitted = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "taskron_jobs_submitted_total",
		Help: "Total number of jobs submitted",
	})

	// JobsTerminated counts jobs that reached a terminal state, labelled by status.
	JobsTerminated = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "taskron_jobs_terminated_total",
		Help: "Total jobs completed or permanently failed, by final status",
	}, []string{"status"})

	// QueueDepth is the current number of jobs waiting to be dispatched.
	QueueDepth = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "taskron_queue_depth",
		Help: "Number of jobs currently waiting in the dispatch queue",
	})

	// NodesByStatus tracks worker node counts by status (idle / busy / offline).
	NodesByStatus = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "taskron_nodes_total",
		Help: "Number of worker nodes by status",
	}, []string{"status"})

	// JobDuration records how long jobs take to execute, labelled by terminal status.
	JobDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "taskron_job_duration_seconds",
		Help:    "Job execution duration in seconds",
		Buckets: prometheus.DefBuckets,
	}, []string{"status"})
)

func init() {
	prometheus.MustRegister(
		JobsSubmitted,
		JobsTerminated,
		QueueDepth,
		NodesByStatus,
		JobDuration,
	)
}
