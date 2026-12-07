// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"gopkg.in/yaml.v3"
	"k8s.io/klog/v2"
)

type SpotInterruptBucket int

func (ib *SpotInterruptBucket) UnmarshallYAML(value *yaml.Node) error {
	var i int

	if err := value.Decode(&i); err != nil {
		return fmt.Errorf("failed to decode spot interrupt bucket: %w", err)
	}

	if i < 0 || i > 4 {
		return fmt.Errorf("invalid spot interrupt bucket: %d", i)
	}
	*ib = SpotInterruptBucket(i)
	return nil
}

//go:embed data/spot-advisor-data.json
var embeddedSpotData []byte

const (
	spotAdvisorJSONURL         = "https://spot-bid-advisor.s3.amazonaws.com/spot-advisor-data.json"
	httpTimeout                = 5 * time.Second
	spotAdvisorDataRefreshTime = 60 * time.Minute
)

// interruptionRange represents AWS spot instance interruption frequency ranges.
type interruptionRange struct {
	Label string `json:"label"`
	Index int    `json:"index"`
	Dots  int    `json:"dots"`
	Max   int    `json:"max"`
}

// instanceType represents AWS EC2 instance type specifications.
type instanceType struct {
	Cores int     `json:"cores"`
	EMR   bool    `json:"emr"`
	RAM   float32 `json:"ram_gb"` //nolint:tagliatelle
}

// spotAdvice represents spot pricing advice for a specific instance type.
type spotAdvice struct {
	Range   SpotInterruptBucket `json:"r"`
	Savings int                 `json:"s"`
}

// osTypes represents spot pricing data by operating system.
type osTypes struct {
	Windows map[string]spotAdvice `json:"Windows"` //nolint:tagliatelle
	Linux   map[string]spotAdvice `json:"Linux"`   //nolint:tagliatelle
}

// SpotAdvisorData represents the complete AWS spot advisor dataset.
type SpotAdvisorData struct { //nolint:govet // Field alignment is less important than JSON tag clarity
	Embedded      bool                    // true if loaded from embedded copy
	FetchedAt     *time.Time              // set if data fetched from URL
	Ranges        []interruptionRange     `json:"ranges"`
	Regions       map[string]osTypes      `json:"spot_advisor"`   //nolint:tagliatelle
	InstanceTypes map[string]instanceType `json:"instance_types"` //nolint:tagliatelle
}

func IsSpotAdvisorDataStale(spotAdvisorData *SpotAdvisorData) bool {
	return spotAdvisorData == nil || spotAdvisorData.Embedded || spotAdvisorData.FetchedAt == nil ||
		time.Since(*spotAdvisorData.FetchedAt) > spotAdvisorDataRefreshTime
}

// Augment instanceTypes data with spot advisor data
func AddSpotAdvisorDataToInstanceTypes(
	ctx context.Context, instanceTypes []InstanceType, region string, spotAdvisorData *SpotAdvisorData,
) {
	if spotAdvisorData.FetchedAt == nil {
		return
	}
	spotAdvisorInstanceData := spotAdvisorData.Regions[region].Linux
	for ind, instType := range instanceTypes {
		if spotData, ok := spotAdvisorInstanceData[instType.TypeName]; ok && instType.SpotSupported {
			instanceTypes[ind].SpotPriceRatio = (100.0 - float64(spotData.Savings)) / 100.0
			instanceTypes[ind].SpotInterruptBucket = spotData.Range
			klog.V(4).Infof("spot advisor data for %s: SpotPriceRatio=%v SpotInterruptBucket=%v",
				instType.TypeName, instanceTypes[ind].SpotPriceRatio, instanceTypes[ind].SpotInterruptBucket)
		}
	}
}

// FetchSpotAdvisorData retrieves spot advisor data from AWS or falls back to embedded data.
func FetchSpotAdvisorData(ctx context.Context) (*SpotAdvisorData, error) {
	client := &http.Client{Timeout: httpTimeout}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spotAdvisorJSONURL, http.NoBody)
	if err != nil {
		klog.Warningf("failed to create request to fetch advisor data from AWS url %s, using embedded data; error %s",
			spotAdvisorJSONURL, err)
		return loadEmbeddedAdvisorData()
	}

	resp, err := client.Do(req)
	if err != nil {
		klog.Warningf("failed to fetch advisor data from AWS url %s, using embedded data; error %s",
			spotAdvisorJSONURL, err)
		return loadEmbeddedAdvisorData()
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		klog.Warningf("non-200 response from AWS advisor API, using embedded data; response code %d",
			resp.StatusCode)
		return loadEmbeddedAdvisorData()
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		klog.Warningf("failed to read advisor response body from AWS url %s, using embedded data; error %s",
			spotAdvisorJSONURL, err)
		return loadEmbeddedAdvisorData()
	}

	var result SpotAdvisorData
	err = json.Unmarshal(body, &result)
	if err != nil {
		klog.Warningf("failed to parse advisor data from AWS url %s, using embedded data; error %s",
			spotAdvisorJSONURL, err)
		return loadEmbeddedAdvisorData()
	}

	klog.V(3).Infof("successfully fetched advisor data from AWS url %s", spotAdvisorJSONURL)
	fetchTime := time.Now()
	result.FetchedAt = &fetchTime
	return &result, nil
}

// loadEmbeddedAdvisorData loads embedded advisor data as fallback.
func loadEmbeddedAdvisorData() (*SpotAdvisorData, error) {
	var result SpotAdvisorData
	err := json.Unmarshal(embeddedSpotData, &result)
	if err != nil {
		return nil, fmt.Errorf("failed to parse embedded spot data: %w", err)
	}

	result.Embedded = true
	klog.V(3).Info("using embedded advisor data")
	return &result, nil
}
