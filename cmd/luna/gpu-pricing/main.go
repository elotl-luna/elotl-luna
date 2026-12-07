// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"

	"github.com/elotl-luna/elotl-luna/pkg/cloudprovider/gcp"
	"google.golang.org/genproto/googleapis/type/money"
)

// Example mappings of name to sanitized name:
//
//	Nvidia Tesla A100 80GB GPU -> nvidia-a100-80gb
//	Nvidia Tesla P4 GPU -> nvidia-tesla-p4
//	Nvidia Tesla V100 GPU -> nvidia-tesla-v100
//	Nvidia Tesla A100 GPU -> nvidia-tesla-a100
//	Nvidia Tesla T4 GPU -> nvidia-tesla-t4
//	Nvidia Tesla K80 GPU -> nvidia-tesla-k80
//	Nvidia L4 GPU -> nvidia-l4-gpu
//	Nvidia Tesla P100 GPU -> nvidia-tesla-p100
//	Nvidia H100 80GB GPU -> nvidia-h100-80gb
//	Nvidia H100 80GB Mega GPU -> nvidia-h100-80gb-mega
//	Nvidia H100 80GB Plus GPU -> nvidia-h100-80gb-mega
func sanitizeGPuName(name string) string {
	splitName := strings.Split(strings.ToLower(name), " ")
	if strings.HasPrefix(name, "Nvidia Tesla A100 80GB GPU") {
		splitName = append(splitName[:1], splitName[2:]...)
	}
	if strings.HasPrefix(name, "Nvidia H100 80GB Mega GPU") {
		return strings.Join(splitName[:4], "-")
	}
	if strings.HasPrefix(name, "Nvidia H100 80GB Plus GPU") {
		splitName[3] = "mega"
		return strings.Join(splitName[:4], "-")
	}
	return strings.Join(splitName[:3], "-")
}

func calculatePrice(m *money.Money) string {
	price := big.NewRat(1, 1)
	sum := price.Add(big.NewRat(m.Units, 1), big.NewRat(int64(m.Nanos), 1_000_000_000))
	return sum.FloatString(2)
}

var regionNames = []string{
	"africa-south1",
	"asia-east1",
	"asia-east2",
	"asia-northeast1",
	"asia-northeast2",
	"asia-northeast3",
	"asia-south1",
	"asia-south2",
	"asia-southeast1",
	"asia-southeast2",
	"asia-southeast3",

	"australia-southeast1",
	"australia-southeast2",

	"europe-central2",
	"europe-north1",
	"europe-north2",
	"europe-southwest1",
	"europe-west1",
	"europe-west10",
	"europe-west12",
	"europe-west2",
	"europe-west3",
	"europe-west4",
	"europe-west6",
	"europe-west8",
	"europe-west9",

	"me-central1",

	"northamerica-northeast1",
	"northamerica-northeast2",
	"northamerica-south1",

	"southamerica-east1",
	"southamerica-west1",

	"us-central1",
	"us-east1",
	"us-east4",
	"us-east5",
	"us-south1",
	"us-west1",
	"us-west2",
	"us-west3",
	"us-west4",
}

func main() {
	for _, reg := range regionNames {
		getForRegion(reg)
	}

}

func getForRegion(region string) {
	fmt.Printf("selected region: %s\n", region)

	filename := "./pkg/cloudprovider/gcp/data/gpu_" + region + ".json"
	fmt.Printf("output will be written to %s file\n", filename)

	c, err := gcp.NewSKUClient(context.Background())
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	skus, err := c.ListOnDemandComputeSKUs()
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	var gpuPricingInRegion []gcp.GPUPricing

	for _, sku := range skus {
		for _, r := range sku.GetServiceRegions() {

			if r == region {
				description := sku.GetDescription()
				if strings.Contains(description, "DWS Defined Duration") {
					// we're skipping pricing for DWS Defined Duration since
					// we don't use dynamic workload scheduler instances
					continue
				}
				gpuName := sanitizeGPuName(description)
				if strings.Contains(gpuName, "reserved") {
					// we're skipping pricing for reserved instances
					// because we don't use GCP reservations
					continue
				}
				fmt.Printf("%s -> %s in region: %s\n", description, gpuName, r)
				pricingInfo := sku.GetPricingInfo()
				gpuPricing := gcp.GPUPricing{
					Name:  gpuName,
					Price: calculatePrice(pricingInfo[0].GetPricingExpression().GetTieredRates()[0].GetUnitPrice()),
				}
				gpuPricingInRegion = append(gpuPricingInRegion, gpuPricing)
			}
		}
	}
	if len(gpuPricingInRegion) == 0 {
		fmt.Printf("no GPUs available in %s.\n", region)
	}

	data, _ := json.Marshal(gpuPricingInRegion)
	f, err := os.Create(filepath.Clean(filename))
	if err != nil {
		fmt.Println(err)
		_ = f.Close()
		return
	}
	_, err = f.Write(data)
	if err != nil {
		fmt.Println(err)
		_ = f.Close()
		return
	}
	fmt.Printf("output saved successfully to %s.\n", filename)
	_ = f.Close()
}
