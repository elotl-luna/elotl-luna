// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/labels"
	v1lister "k8s.io/client-go/listers/core/v1"
	v1storagelister "k8s.io/client-go/listers/storage/v1"
	"k8s.io/client-go/tools/record"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/elotl-luna/elotl-luna/pkg/configuration"
	"github.com/elotl-luna/elotl-luna/pkg/luna"
)

func NewMutatingHandler(
	conf *luna.LunaOptions,
	pvcLister v1lister.PersistentVolumeClaimLister,
	pvLister v1lister.PersistentVolumeLister,
	scLister v1storagelister.StorageClassLister,
	cloudProvider string,
	eventRecorder record.EventRecorder,
) (admission.Handler, error) {
	thresholds, err := NewBinSelectionThresholds(
		conf.BinSelectPodCpuThreshold,
		conf.BinSelectPodMemoryThreshold,
		conf.BinSelectPodGPUThreshold,
	)
	if err != nil {
		return nil, err
	}
	klog.Infof("bin-select thresholds cpu=%s,mem=%s,gpu=%s", thresholds.Cpu.String(), thresholds.Mem.String(), thresholds.GPU.String())

	podSelectors, err := getPodSelectors(conf.Labels)
	if err != nil {
		return nil, err
	}

	podConf := configuration.NewPodStorageConf(pvcLister, pvLister, scLister)

	return &MutatingHandler{
		podSelectors:        podSelectors,
		podAnnotationsMap:   getPodAnnotationsMap(conf.PodAnnotations),
		podConf:             podConf,
		placeBoundPVC:       conf.PlaceBoundPVC,
		placeNodeSelector:   conf.PlaceNodeSelector,
		namespacesExclude:   conf.NamespacesExclude,
		reuseBinSelectNodes: conf.ReuseBinSelectNodes,
		skipIgnoredPods:     conf.SkipIgnoredPods,
		thresholdCpu:        thresholds.Cpu,
		thresholdMemory:     thresholds.Mem,
		thresholdGPU:        thresholds.GPU,
		appName:             conf.AppName,
		archFilter:          conf.NodeArchitecture,
		cloudProvider:       cloudProvider,
		eventRecorder:       eventRecorder,
		gpuLabel:            conf.GpuLabel.String(),
	}, nil
}

func getPodSelectors(podLabels string) (podSelectors []labels.Selector, err error) {
	if podLabels != "" {
		podLabelList := strings.Split(podLabels, ",")
		for _, label := range podLabelList {
			selector, err := labels.Parse(label)
			if err != nil {
				return nil, fmt.Errorf("unable to parse label %s: %s", label, err)
			}
			podSelectors = append(podSelectors, selector)
		}
	}
	return podSelectors, nil
}

func getPodAnnotationsMap(podAnnotations string) map[string]string {
	podAnnotationsMap := make(map[string]string)
	if podAnnotations != "" {
		podAnnotationsList := strings.Split(podAnnotations, ",")
		for _, annotation := range podAnnotationsList {
			parts := strings.Split(annotation, "=")
			ignoringAnnotation := true
			if len(parts) == 2 {
				key := strings.TrimSpace(parts[0])
				value := strings.TrimSpace(parts[1])
				if len(key) > 0 && len(value) > 0 {
					podAnnotationsMap[key] = value
					ignoringAnnotation = false
				}
			}
			if ignoringAnnotation {
				klog.Warningf("unexpected format for podAnnotation %s, ignoring", annotation)
			}
		}
	}
	return podAnnotationsMap
}
