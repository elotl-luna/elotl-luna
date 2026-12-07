// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/klog/v2"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider"
)

type unavailableNodeType struct {
	Timestamp time.Time `json:"timestamp"`
	Reason    string    `json:"reason"`
}

type Store struct {
	sync.RWMutex

	ctx       context.Context
	namespace string
	name      string

	configMapInterface typedcorev1.ConfigMapInterface

	idleNodeDeadlines map[string]time.Time
	scaleRequests     map[string]*cloudprovider.ScaleRequest
	// XXX unavailableNodeTypeDeadlines is deprecated and will be eventually removed
	unavailableNodeTypeDeadlines map[string]time.Time
	unavailableNodeTypes         map[string]unavailableNodeType
	subnetsWithNoFreeAddresses   map[string]time.Time
	nodepoolsWithIncompatOps     map[string]time.Time
	clusterWithTooManyOps        time.Time
}

func NewStore(
	ctx context.Context,
	namespace string,
	name string,
	getter typedcorev1.ConfigMapsGetter,
) (*Store, error) {
	if name == "" {
		// in dual mode, we use separate stores for bin-packing and bin-selection
		// to avoid using locks. In a single mode (bin-selection/bin-packing) let's use hardcoded name.
		name = configMapName
	}
	configMapInterface := getter.ConfigMaps(namespace)
	var (
		store = &Store{
			ctx:                          ctx,
			namespace:                    namespace,
			configMapInterface:           configMapInterface,
			idleNodeDeadlines:            make(map[string]time.Time),
			unavailableNodeTypeDeadlines: make(map[string]time.Time),
			unavailableNodeTypes:         make(map[string]unavailableNodeType),
			scaleRequests:                make(map[string]*cloudprovider.ScaleRequest),
			subnetsWithNoFreeAddresses:   make(map[string]time.Time),
			nodepoolsWithIncompatOps:     make(map[string]time.Time),
			name:                         name,
		}
		err = store.load()
	)
	return store, err
}

// Currently we can only have one luna-manager instance running. If we want
// to have multiple instances of luna-manager running, we’ll have to make the
// the configuration map’s name configurable.
const (
	configMapName = "nodemanager-state"

	IdleNodeDeadlinesKey            = "idle-node-deadlines"
	UnavailableNodeTypeDeadlinesKey = "unavailable-node-type-deadlines"
	UnavailableNodeTypesKey         = "unavailable-node-types"
	ScaleRequestsKey                = "scale-requests"
	SubnetsWithNoFreeAddressesKey   = "subnets-with-no-free-addresses"
	NodepoolsWithIncompatOpsKey     = "nodepools-with-incompat-ops"
)

func (s *Store) configMap(values map[string][]byte) *v1.ConfigMap {
	return &v1.ConfigMap{
		TypeMeta: metav1.TypeMeta{
			Kind:       "ConfigMap",
			APIVersion: "v1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      s.name,
			Namespace: s.namespace,
		},
		BinaryData: values,
	}
}

func (s *Store) read() (
	map[string][]byte, error,
) {
	var configMap, err = s.configMapInterface.Get(
		s.ctx, s.name, metav1.GetOptions{},
	)
	if err != nil {
		// If the configuration map doesn't exist, try to create it. We do this
		// to ensure we have to proper permissions before luna-manager does any work.
		if errors.IsNotFound(err) {
			values := make(map[string][]byte)
			_, err = s.configMapInterface.Create(
				s.ctx, s.configMap(values), metav1.CreateOptions{},
			)
			if err == nil {
				return values, nil
			}
		}
		return nil, err
	}

	return configMap.BinaryData, nil
}

func (s *Store) write(values map[string][]byte) error {
	configMap := s.configMap(values)
	_, err := s.configMapInterface.Update(
		s.ctx, configMap, metav1.UpdateOptions{},
	)
	if errors.IsNotFound(err) {
		_, err = s.configMapInterface.Create(
			s.ctx, configMap, metav1.CreateOptions{},
		)
	}

	return err
}

func parseData(configMap map[string][]byte, key string, output any) error {
	data, found := configMap[key]
	if found {
		var err = json.Unmarshal(data, output)
		if err != nil {
			return fmt.Errorf("unable to decode config map value %s: %s", key, err)
		}
	} else {
		klog.V(4).Infof("%s not found", key)
	}
	return nil
}

func (s *Store) load() error {
	configMap, err := s.read()
	if err != nil {
		return err
	}

	for _, i := range []struct {
		key    string
		output any
	}{
		{IdleNodeDeadlinesKey, &s.idleNodeDeadlines},
		{UnavailableNodeTypeDeadlinesKey, &s.unavailableNodeTypeDeadlines},
		{UnavailableNodeTypesKey, &s.unavailableNodeTypes},
		{ScaleRequestsKey, &s.scaleRequests},
		{SubnetsWithNoFreeAddressesKey, &s.subnetsWithNoFreeAddresses},
		{NodepoolsWithIncompatOpsKey, &s.nodepoolsWithIncompatOps},
	} {
		if err := parseData(configMap, i.key, i.output); err != nil {
			return err
		}
	}

	return nil
}

func (s *Store) Save() error {
	s.RLock()
	defer s.RUnlock()
	idleNodeDeadlinesJson, err := json.Marshal(&s.idleNodeDeadlines)
	if err != nil {
		return err
	}
	unavailableNodeTypeDeadlinesJson, err := json.Marshal(&s.unavailableNodeTypeDeadlines)
	if err != nil {
		return err
	}
	unavailableNodeTypesJson, err := json.Marshal(&s.unavailableNodeTypes)
	if err != nil {
		return err
	}
	scaleRequestsJson, err := json.Marshal(&s.scaleRequests)
	if err != nil {
		return err
	}
	subnetsWithNoFreeAddressesJson, err := json.Marshal(&s.subnetsWithNoFreeAddresses)
	if err != nil {
		return err
	}
	nodepoolsWithIncompatOpsJson, err := json.Marshal(&s.nodepoolsWithIncompatOps)
	if err != nil {
		return err
	}
	var output = map[string][]byte{
		IdleNodeDeadlinesKey:            idleNodeDeadlinesJson,
		UnavailableNodeTypeDeadlinesKey: unavailableNodeTypeDeadlinesJson,
		UnavailableNodeTypesKey:         unavailableNodeTypesJson,
		ScaleRequestsKey:                scaleRequestsJson,
		SubnetsWithNoFreeAddressesKey:   subnetsWithNoFreeAddressesJson,
		NodepoolsWithIncompatOpsKey:     nodepoolsWithIncompatOpsJson,
	}
	return s.write(output)
}

// nodesDeadlines is a map of node's names with their deadlines, each of the nodes
// in the list that hasn't already been marked as idle will have its deadline
// set to an appropriate `deadline` from the map. After which it will be
// marked as expired and be returned by GetExpiredNodes.
func (s *Store) SetIdleNodesDeadline(
	nodesDeadlines map[string]time.Time, nodeTerminationReason map[string]TerminationCause,
) []string {
	s.Lock()
	defer s.Unlock()
	newIdleNodeDeadlines := make(map[string]time.Time)
	notReportedIdleNow := make([]string, 0)

	for name, deadline := range nodesDeadlines {
		if existingDeadline, found := s.idleNodeDeadlines[name]; !found {
			newIdleNodeDeadlines[name] = deadline
		} else if deadline.Before(existingDeadline) {
			newIdleNodeDeadlines[name] = deadline
		} else {
			newIdleNodeDeadlines[name] = existingDeadline
		}
		klog.V(2).Infof("Node %s will be terminated at %v due to %s",
			name, newIdleNodeDeadlines[name], nodeTerminationReason[name])
	}

	for name := range s.idleNodeDeadlines {
		if _, found := newIdleNodeDeadlines[name]; !found {
			notReportedIdleNow = append(notReportedIdleNow, name)
			delete(s.idleNodeDeadlines, name)
		}
	}
	s.idleNodeDeadlines = newIdleNodeDeadlines
	return notReportedIdleNow
}

func (s *Store) GetExpiredNodes(deadline time.Time) []string {
	s.RLock()
	defer s.RUnlock()
	var results []string
	for name, timestamp := range s.idleNodeDeadlines {
		if timestamp.Before(deadline) {
			results = append(results, name)
		}
	}
	return results
}

func (s *Store) GetIdleNodes(deadline time.Time) []string {
	s.RLock()
	defer s.RUnlock()
	results := slices.Collect(maps.Keys(s.idleNodeDeadlines))
	return results
}

func deadline(duration time.Duration) time.Time {
	return time.Now().UTC().Add(duration)
}

func (s *Store) MarkNodeTypeAsUnavailableUntil(
	name string,
	reason string,
	duration time.Duration,
) {
	s.Lock()
	defer s.Unlock()
	s.unavailableNodeTypes[name] = unavailableNodeType{deadline(duration), reason}
}

func (s *Store) IsNodeTypeAvailable(
	name string,
	callback func(string),
) bool {
	s.Lock()
	defer s.Unlock()
	var (
		now         = time.Now().UTC()
		item, found = s.unavailableNodeTypes[name]
	)
	switch {
	case !found:
		// XXX unavailableNodeTypeDeadlines is deprecated
		var deadline, found = s.unavailableNodeTypeDeadlines[name]
		switch {
		case !found:
			return true
		case now.After(deadline):
			delete(s.unavailableNodeTypeDeadlines, name)
			return true
		default:
			return false
		}
	case now.After(item.Timestamp):
		delete(s.unavailableNodeTypes, name)
		callback(item.Reason)
		return true
	default:
		return false
	}
}

func (s *Store) GetScaleRequests() map[string]*cloudprovider.ScaleRequest {
	s.RLock()
	defer s.RUnlock()
	var ret = make(map[string]*cloudprovider.ScaleRequest)
	for key, value := range s.scaleRequests {
		ret[key] = value
	}
	return ret
}

func (s *Store) SetScaleRequests(values map[string]*cloudprovider.ScaleRequest) {
	s.Lock()
	defer s.Unlock()
	s.scaleRequests = values
}

func (s *Store) MarkSubnetAsUnavailableUntil(
	name string,
	duration time.Duration,
) {
	s.Lock()
	defer s.Unlock()
	if len(name) == 0 {
		klog.V(3).Infof("Note: marking empty subnet as unavailable")
	}
	s.subnetsWithNoFreeAddresses[name] = deadline(duration)
}

func (s *Store) IsSubnetAvailable(name string, currentTime time.Time) bool {
	s.Lock()
	defer s.Unlock()
	deadline, found := s.subnetsWithNoFreeAddresses[name]
	if !found {
		return true
	} else if currentTime.After(deadline) {
		delete(s.subnetsWithNoFreeAddresses, name)
		return true
	}
	return false
}

func (s *Store) MarkNodepoolAsUnavailableUntil(
	name string,
	duration time.Duration,
) {
	s.Lock()
	defer s.Unlock()
	if len(name) == 0 {
		klog.V(3).Infof("Note: marking empty nodepool as unavailable")
	}
	s.nodepoolsWithIncompatOps[name] = deadline(duration)
}

func (s *Store) IsNodepoolAvailable(name string, currentTime time.Time) bool {
	s.Lock()
	defer s.Unlock()
	deadline, found := s.nodepoolsWithIncompatOps[name]
	if !found {
		return true
	} else if currentTime.After(deadline) {
		delete(s.nodepoolsWithIncompatOps, name)
		return true
	}
	return false
}

func (s *Store) MarkClusterAsUnavailableUntil(duration time.Duration) {
	s.Lock()
	defer s.Unlock()
	s.clusterWithTooManyOps = deadline(duration)
}

func (s *Store) IsClusterAvailable(currentTime time.Time) bool {
	s.RLock()
	defer s.RUnlock()
	return currentTime.After(s.clusterWithTooManyOps)
}
