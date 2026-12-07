// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package luna

import (
	"fmt"

	"github.com/elotl-luna/elotl-luna/pkg/labelkeys"
)

type SelectedPacking string
type LogPrefix string
type PackingMode string

const (
	AppSuffixBinSelection = "bin-sel"
	AppSuffixBinPacking   = "bin-pack"
)

const (
	BinPackingMode   PackingMode = "bin-packing"
	BinSelectionMode PackingMode = "bin-selection"
)

const (
	LunaNodeKeyPrefix  = labelkeys.NodePrefix
	NodeManagedByKey   = LunaNodeKeyPrefix + "managed-by"
	NodePoolNameKey    = LunaNodeKeyPrefix + "node-pool-name" // Bin-select pod annotation (webhook), Luna node label (OKE)
	NodeSelectorKey    = LunaNodeKeyPrefix + "destination"
	SetNodeSelectorKey = LunaNodeKeyPrefix + "set-destination" // Bin-select pod annotation -> webhook uses val for reuse NodeSelectorKey
	NodeCreatedByKey   = LunaNodeKeyPrefix + "created-by"
	NodeModeKey        = LunaNodeKeyPrefix + "mode"
	NodeDoNotRemoveKey = LunaNodeKeyPrefix + "do-not-remove" // If true do not remove node
	NodeFinalizerKey   = LunaNodeKeyPrefix + "graceful-termination"
	NodePoolBPGroupKey = LunaNodeKeyPrefix + "bin-pack-group" // Used to support multiple active bin-pack nodepools
	NodeCreatedByValue = "luna"
	LunaPodKeyPrefix   = labelkeys.PodPrefix
	PodIgnoreKey       = LunaPodKeyPrefix + "ignore"     // Ignore pods with this annotation set to true
	PodManagedByKey    = LunaPodKeyPrefix + "managed-by" // On Luna-managed pods (webhook)
	PodRetryCountKey   = LunaPodKeyPrefix + "retry-count"
)

func BinPackingAppName(lunaAppName string) string {
	return fmt.Sprintf("%s-%s", lunaAppName, AppSuffixBinPacking)
}

func BinSelectionAppName(lunaAppName string) string {
	return fmt.Sprintf("%s-%s", lunaAppName, AppSuffixBinSelection)
}
