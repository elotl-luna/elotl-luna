// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/tools/record"
	"k8s.io/klog/v2"
)

const MissingResourceRequestEvent = "MissingResourceRequest"

func CreateEventRecorder(kubeClient *kubernetes.Clientset, eventSourceComponent string) record.EventRecorder {
	eventBroadcaster := record.NewBroadcaster()
	eventBroadcaster.StartLogging(klog.Infof)
	eventBroadcaster.StartRecordingToSink(&typedcorev1.EventSinkImpl{Interface: kubeClient.CoreV1().Events("")})
	return eventBroadcaster.NewRecorder(scheme.Scheme, v1.EventSource{Component: eventSourceComponent})
}

func RecordPodEvent(
	eventRecorder record.EventRecorder, podName, podNamespace, eventType, reason, message string, podUid types.UID,
) {
	object := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: podName, Namespace: podNamespace, UID: podUid}}
	eventRecorder.Event(object, eventType, reason, message)
}
