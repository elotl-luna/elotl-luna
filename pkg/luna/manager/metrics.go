// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

const (
	metricNamespace = "elotl"
	metricSubSystem = "luna"

	ActionLabelKey       = "action"
	ActionLabelValueDown = "down"
	ActionLabelValueUp   = "up"

	NodePackingModeLabelKey = "node_packing_mode"

	NodeStateLabelKey           = "node_state"
	NodeStateLabelValueReady    = "ready"
	NodeStateLabelValueNotReady = "not_ready"

	NodeTypeLabelKey = "node_type"

	SpotLabelKey   = "spot"
	SubnetLabelKey = "subnet"

	ResultLabelKey          = "result"
	ResultLabelValueSuccess = "success"
	ResultLabelValueFailure = "error"

	ReasonLabelKey                  = "reason"
	ReasonLabelValuePendingMismatch = "pending_reason_mismatch"
	ReasonLabelValuePvcBound        = "pvc_bound"
)

type Metrics struct {
	ScaleActions                            *prometheus.CounterVec
	ScaleErrors                             *prometheus.CounterVec
	StartedNodeTypes                        *prometheus.CounterVec
	NodeStartupDuration                     *prometheus.HistogramVec
	PodsEvicted                             *prometheus.CounterVec
	NodesDrained                            *prometheus.CounterVec
	NodesRemoved                            *prometheus.CounterVec
	UnschedulablePods                       *prometheus.GaugeVec
	ClusterGPUExceeded                      *prometheus.CounterVec
	PodsSkipped                             *prometheus.GaugeVec
	NodesScaleUpRequestExpired              *prometheus.CounterVec
	InsufficientFreeAddressesInSubnetThrown *prometheus.CounterVec
	BackoffActive                           *prometheus.GaugeVec
}

var packingModes = []string{
	string(luna.BinPackingMode),
	string(luna.BinSelectionMode),
}

func actionModeMetric(name, help string) *prometheus.CounterVec {
	var metric = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricNamespace,
			Subsystem: metricSubSystem,
			Name:      name,
			Help:      help,
		},
		[]string{ActionLabelKey, NodePackingModeLabelKey},
	)
	for _, actionValue := range []string{ActionLabelValueUp, ActionLabelValueDown} {
		for _, packingMode := range packingModes {
			var labels = prometheus.Labels{
				ActionLabelKey:          actionValue,
				NodePackingModeLabelKey: packingMode,
			}
			metric.With(labels).Add(0)
		}
	}
	return metric
}

func scaleErrorsMetric(name, help string) *prometheus.CounterVec {
	var metric = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricNamespace,
			Subsystem: metricSubSystem,
			Name:      name,
			Help:      help,
		},
		[]string{
			ActionLabelKey,
			NodePackingModeLabelKey,
			NodeTypeLabelKey,
			ReasonLabelKey,
			SpotLabelKey,
			SubnetLabelKey,
		},
	)
	for _, actionValue := range []string{ActionLabelValueUp, ActionLabelValueDown} {
		for _, packingMode := range packingModes {
			var labels = prometheus.Labels{
				ActionLabelKey:          actionValue,
				NodePackingModeLabelKey: packingMode,
				NodeTypeLabelKey:        "",
				ReasonLabelKey:          "",
				SpotLabelKey:            "",
				SubnetLabelKey:          "",
			}
			metric.With(labels).Add(0)
		}
	}
	return metric
}

func backoffActiveMetric(name, help string) *prometheus.GaugeVec {
	return promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: metricNamespace,
			Subsystem: metricSubSystem,
			Name:      name,
			Help:      help,
		},
		[]string{
			NodeTypeLabelKey,
			ReasonLabelKey,
		},
	)
}

// Return an initialized metric with a node packing mode label.
func packingModeMetric(name, help string) *prometheus.CounterVec {
	var m = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricNamespace,
			Subsystem: metricSubSystem,
			Name:      name,
			Help:      help,
		},
		[]string{NodePackingModeLabelKey},
	)

	for _, packingMode := range packingModes {
		var labels = prometheus.Labels{NodePackingModeLabelKey: packingMode}
		m.With(labels).Add(0)
	}
	return m
}

// Return an initialized metric with result and node packing mode labels.
func resultPackingModeMetric(name, help string) *prometheus.CounterVec {
	var m = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricNamespace,
			Subsystem: metricSubSystem,
			Name:      name,
			Help:      help,
		},
		[]string{ResultLabelKey, NodePackingModeLabelKey},
	)

	for _, result := range []string{
		ResultLabelValueSuccess, ResultLabelValueFailure,
	} {
		for _, packingMode := range packingModes {
			var labels = prometheus.Labels{
				ResultLabelKey:          result,
				NodePackingModeLabelKey: packingMode,
			}
			m.With(labels).Add(0)
		}
	}
	return m
}

func NewMetrics() *Metrics {
	startedNodeTypes := promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricNamespace,
			Subsystem: metricSubSystem,
			Name:      "started_node_types_total",
			Help:      "Counts total number of started nodes, grouped by node_type label.",
		},
		[]string{NodeTypeLabelKey, NodePackingModeLabelKey},
	)
	nodeStartupDuration := promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: metricNamespace,
			Subsystem: metricSubSystem,
			Name:      "node_startup_duration_seconds",
			Help:      "Counts seconds between ScaleUp Request creation and marking as succeeded",
		},
		[]string{NodePackingModeLabelKey},
	)
	for _, packingMode := range packingModes {
		var labels = prometheus.Labels{NodePackingModeLabelKey: packingMode}
		nodeStartupDuration.With(labels).Observe(0)
	}
	nodesRemoved := promauto.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricNamespace,
			Subsystem: metricSubSystem,
			Name:      "nodes_removed_total",
			Help: "Counts nodes removed from cluster (ready or not before cordoning, see <node_state> label)." +
				"Can be aggregated by availability <zone> label." +
				"High rate of nodes_removed_total{node_state=\"not_ready\"} indicates a problem with added nodes " +
				"(which are not ready, so they are getting removed)",
		},
		[]string{NodeStateLabelKey, NodePackingModeLabelKey},
	)
	for _, packingMode := range packingModes {
		for _, state := range []string{
			NodeStateLabelValueReady,
			NodeStateLabelValueNotReady,
		} {
			var labels = prometheus.Labels{
				NodeStateLabelKey:       state,
				NodePackingModeLabelKey: packingMode,
			}
			nodesRemoved.With(labels).Add(0)
		}
	}
	unschedulablePods := promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: metricNamespace,
			Subsystem: metricSubSystem,
			Name:      "unschedulable_pods",
			Help:      "This gauge is set to current number of unschedulable pods considered by luna-manager",
		},
		[]string{NodePackingModeLabelKey},
	)
	for _, packingMode := range packingModes {
		var labels = prometheus.Labels{NodePackingModeLabelKey: packingMode}
		unschedulablePods.With(labels).Add(0)
	}
	podsSkipped := promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: metricNamespace,
			Subsystem: metricSubSystem,
			Name:      "pods_skipped",
			Help: "Number of skipped pods (in the last loop iteration) for various reasons. " +
				"Use reason label to see why those are skipped.",
		},
		[]string{ReasonLabelKey, NodePackingModeLabelKey},
	)
	for _, packingMode := range packingModes {
		for _, reason := range []string{
			ReasonLabelValuePendingMismatch,
			ReasonLabelValuePvcBound,
		} {
			var labels = prometheus.Labels{
				ReasonLabelKey:          reason,
				NodePackingModeLabelKey: packingMode,
			}
			podsSkipped.With(labels).Set(0)
		}
	}
	var (
		scaleActions = actionModeMetric(
			"scale_actions_total",
			"Counts total number of scale actions done by luna-manager."+
				"Labels: action (up/down), packing mode",
		)
		scaleErrors = scaleErrorsMetric(
			"scale_errors_total",
			"Counts total number of scale errors."+
				"Labels: action (up/down), packing mode",
		)
		podsEvicted = resultPackingModeMetric(
			"pods_evicted_total",
			"Counts pods evictions (successful or not, see <result> label)",
		)
		nodesDrained = resultPackingModeMetric(
			"nodes_drained_total",
			"Counts node drain actions (successful or not, see <ok> label)",
		)
		clusterGPUExceeded = packingModeMetric(
			"gpu_requests_exceeding_cluster_limit",
			"Counts number of attempts when pod requests exceeds cluster GPU limit",
		)
		nodesScaleUpRequestExpired = packingModeMetric(
			"nodes_scale_up_request_expired_total",
			"Counts number of nodes scale up requests expirations",
		)
		insufficientFreeAddressesInSubnetThrown = packingModeMetric(
			"insufficient_free_addresses_in_subnet_errors_total",
			"Counts number of insufficient free addresses in subnet errors",
		)
		backoffActive = backoffActiveMetric(
			"backoff_active",
			"Indicates whether a node type is currently in backoff (1) or not (0), "+
				"labeled by node type and reason.",
		)
	)

	return &Metrics{
		ScaleActions:                            scaleActions,
		ScaleErrors:                             scaleErrors,
		StartedNodeTypes:                        startedNodeTypes,
		NodeStartupDuration:                     nodeStartupDuration,
		PodsEvicted:                             podsEvicted,
		NodesDrained:                            nodesDrained,
		NodesRemoved:                            nodesRemoved,
		UnschedulablePods:                       unschedulablePods,
		ClusterGPUExceeded:                      clusterGPUExceeded,
		PodsSkipped:                             podsSkipped,
		NodesScaleUpRequestExpired:              nodesScaleUpRequestExpired,
		InsufficientFreeAddressesInSubnetThrown: insufficientFreeAddressesInSubnetThrown,
		BackoffActive:                           backoffActive,
	}
}
