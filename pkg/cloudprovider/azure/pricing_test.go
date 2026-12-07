// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/assert"
)

const (
	responsePage1 = `
{
  "BillingCurrency":"USD",
  "CustomerEntityId":"Default",
  "CustomerEntityType":"Retail",
  "Items":[
    {
      "currencyCode":"USD",
      "tierMinimumUnits":0.0,
      "retailPrice":1.085,
      "unitPrice":1.085,
      "armRegionName":"eastus",
      "location":"US East",
      "effectiveStartDate":"2019-02-01T00:00:00Z",
      "meterId":"00584f22-3dbb-4763-907e-e8261ab6b43e",
      "meterName":"H16",
      "productId":"DZH318Z0BXDW",
      "skuId":"DZH318Z0BXDW/001W",
      "productName":"Virtual Machines H Promo Series",
      "skuName":"H16",
      "serviceName":"Virtual Machines",
      "serviceId":"DZH313Z7MMC8",
      "serviceFamily":"Compute",
      "unitOfMeasure":"1 Hour",
      "type":"Consumption",
      "isPrimaryMeterRegion":true,
      "armSkuName":"Standard_H16_Promo"
    },
    {
      "currencyCode":"USD",
      "tierMinimumUnits":0.0,
      "retailPrice":1.5365,
      "unitPrice":1.5365,
      "armRegionName":"eastus",
      "location":"US East",
      "effectiveStartDate":"2018-05-01T00:00:00Z",
      "meterId":"005c7d8a-2d63-4d43-bf78-c75346687b0e",
      "meterName":"M8-4ms",
      "productId":"DZH318Z0BQ4W",
      "skuId":"DZH318Z0BQ4W/01CF",
      "productName":"Virtual Machines MS Series",
      "skuName":"M8-4ms",
      "serviceName":"Virtual Machines",
      "serviceId":"DZH313Z7MMC8",
      "serviceFamily":"Compute",
      "unitOfMeasure":"1 Hour",
      "type":"Consumption",
      "isPrimaryMeterRegion":false,
      "armSkuName":"Standard_M8-4ms"
    }
  ],
  "NextPageLink":"https://prices.azure.com:443/api/retail/prices?$filter=armRegionName%20eq%20%27eastus%27%20and%20serviceName%20eq%20%27Virtual%20Machines%27%20and%20priceType%20eq%20%27Consumption%27%20and%20endswith%28skuName%2C%20%27Low%20Priority%27%29%20eq%20false%20and%20endswith%28skuName%2C%20%27Spot%27%29%20eq%20false%20and%20endswith%28ProductName%2C%20%27Windows%27%29%20eq%20false&$skip=100",
  "Count":2
}
`
	responsePage2 = `
{
  "BillingCurrency":"USD",
  "CustomerEntityId":"Default",
  "CustomerEntityType":"Retail",
  "Items":[
    {
      "currencyCode":"USD",
      "tierMinimumUnits":0.0,
      "retailPrice":2.016,
      "unitPrice":2.016,
      "armRegionName":"eastus",
      "location":"US East",
      "effectiveStartDate":"2021-05-01T00:00:00Z",
      "meterId":"28c8d186-cb1d-5389-9b69-92584aba650f",
      "meterName":"E64s v5",
      "productId":"DZH318Z096SR",
      "skuId":"DZH318Z096SR/0130",
      "productName":"Virtual Machines Esv5 Series",
      "skuName":"E64s v5",
      "serviceName":"Virtual Machines",
      "serviceId":"DZH313Z7MMC8",
      "serviceFamily":"Compute",
      "unitOfMeasure":"1 Hour",
      "type":"Consumption",
      "isPrimaryMeterRegion":true,
      "armSkuName":"Standard_E64s_v5"
    },
    {
      "currencyCode":"USD",
      "tierMinimumUnits":0.0,
      "retailPrice":3.233,
      "unitPrice":3.233,
      "armRegionName":"eastus",
      "location":"US East",
      "effectiveStartDate":"2021-10-01T00:00:00Z",
      "meterId":"2978badc-2551-53a9-b64d-39ab56d6de53",
      "meterName":"DC48as v5",
      "productId":"DZH318Z09B6C",
      "skuId":"DZH318Z09B6C/000D",
      "productName":"DCasv5-series Linux",
      "skuName":"Standard_DC48as_v5",
      "serviceName":"Virtual Machines",
      "serviceId":"DZH313Z7MMC8",
      "serviceFamily":"Compute",
      "unitOfMeasure":"1 Hour",
      "type":"Consumption",
      "isPrimaryMeterRegion":true,
      "armSkuName":"Standard_DC48as_v5"
    }
  ],
  "NextPageLink":null,
  "Count":2
}
`
)

var expected = []RetailPricePageItem{
	{
		CurrencyCode:     "USD",
		TierMinimumUnits: 0,
		RetailPrice:      1.085,
		UnitPrice:        1.085,
		ArmRegionName:    "eastus",
		Location:         "US East",
		EffectiveStartDate: time.Date(
			2019, 2, 1, 0, 0, 0, 0, time.UTC),
		MeterID:              "00584f22-3dbb-4763-907e-e8261ab6b43e",
		MeterName:            "H16",
		ProductID:            "DZH318Z0BXDW",
		SkuID:                "DZH318Z0BXDW/001W",
		ProductName:          "Virtual Machines H Promo Series",
		SkuName:              "H16",
		ServiceName:          "Virtual Machines",
		ServiceID:            "DZH313Z7MMC8",
		ServiceFamily:        "Compute",
		UnitOfMeasure:        "1 Hour",
		Type:                 "Consumption",
		IsPrimaryMeterRegion: true,
		ArmSkuName:           "Standard_H16_Promo",
		EffectiveEndDate: time.Date(
			1, 1, 1, 0, 0, 0, 0, time.UTC),
		ReservationTerm: "",
	},
	{
		CurrencyCode:     "USD",
		TierMinimumUnits: 0,
		RetailPrice:      1.5365,
		UnitPrice:        1.5365,
		ArmRegionName:    "eastus",
		Location:         "US East",
		EffectiveStartDate: time.Date(
			2018, 5, 1, 0, 0, 0, 0, time.UTC),
		MeterID:              "005c7d8a-2d63-4d43-bf78-c75346687b0e",
		MeterName:            "M8-4ms",
		ProductID:            "DZH318Z0BQ4W",
		SkuID:                "DZH318Z0BQ4W/01CF",
		ProductName:          "Virtual Machines MS Series",
		SkuName:              "M8-4ms",
		ServiceName:          "Virtual Machines",
		ServiceID:            "DZH313Z7MMC8",
		ServiceFamily:        "Compute",
		UnitOfMeasure:        "1 Hour",
		Type:                 "Consumption",
		IsPrimaryMeterRegion: false,
		ArmSkuName:           "Standard_M8-4ms",
		EffectiveEndDate: time.Date(
			1, 1, 1, 0, 0, 0, 0, time.UTC),
		ReservationTerm: "",
	},
	{
		CurrencyCode:     "USD",
		TierMinimumUnits: 0,
		RetailPrice:      2.016,
		UnitPrice:        2.016,
		ArmRegionName:    "eastus",
		Location:         "US East",
		EffectiveStartDate: time.Date(
			2021, 5, 1, 0, 0, 0, 0, time.UTC),
		MeterID:              "28c8d186-cb1d-5389-9b69-92584aba650f",
		MeterName:            "E64s v5",
		ProductID:            "DZH318Z096SR",
		SkuID:                "DZH318Z096SR/0130",
		ProductName:          "Virtual Machines Esv5 Series",
		SkuName:              "E64s v5",
		ServiceName:          "Virtual Machines",
		ServiceID:            "DZH313Z7MMC8",
		ServiceFamily:        "Compute",
		UnitOfMeasure:        "1 Hour",
		Type:                 "Consumption",
		IsPrimaryMeterRegion: true,
		ArmSkuName:           "Standard_E64s_v5",
		EffectiveEndDate: time.Date(
			1, 1, 1, 0, 0, 0, 0, time.UTC),
		ReservationTerm: "",
	},
	{
		CurrencyCode:     "USD",
		TierMinimumUnits: 0,
		RetailPrice:      3.233,
		UnitPrice:        3.233,
		ArmRegionName:    "eastus",
		Location:         "US East",
		EffectiveStartDate: time.Date(
			2021, 10, 1, 0, 0, 0, 0, time.UTC),
		MeterID:              "2978badc-2551-53a9-b64d-39ab56d6de53",
		MeterName:            "DC48as v5",
		ProductID:            "DZH318Z09B6C",
		SkuID:                "DZH318Z09B6C/000D",
		ProductName:          "DCasv5-series Linux",
		SkuName:              "Standard_DC48as_v5",
		ServiceName:          "Virtual Machines",
		ServiceID:            "DZH313Z7MMC8",
		ServiceFamily:        "Compute",
		UnitOfMeasure:        "1 Hour",
		Type:                 "Consumption",
		IsPrimaryMeterRegion: true,
		ArmSkuName:           "Standard_DC48as_v5",
		EffectiveEndDate: time.Date(
			1, 1, 1, 0, 0, 0, 0, time.UTC),
		ReservationTerm: "",
	},
}

func TestGetPrices(t *testing.T) {
	c := NewClient()
	priceFilters := PriceFilters{
		ArmRegionName:      "eastus",
		ServiceName:        "Virtual Machines",
		PriceType:          "Consumption",
		ExcludeLowPriority: true,
		ExcludeSpotVMs:     true,
		ExcludeWindows:     true,
	}

	setupHttpMock()

	res, err := c.GetPrices(&priceFilters)
	resValue := *res

	httpmock.DeactivateAndReset()

	assert.Nil(t, err, "expecting nil error")
	assert.Equal(t, expected, resValue, "result should be equal to expected")
}

func setupHttpMock() {
	httpmock.Activate()
	path := "https://prices.azure.com/api/retail/prices?$filter=armRegionName+eq+%27eastus%27+and+serviceName+eq+%27Virtual+Machines%27+and+priceType+eq+%27Consumption%27+and+serviceName+eq+%27Virtual+Machines%27+and+endswith%28skuName%2C+%27Low+Priority%27%29+eq+false+and+endswith%28skuName%2C+%27Spot%27%29+eq+false+and+endswith%28ProductName%2C+%27Windows%27%29+eq+false"
	httpmock.RegisterResponder(
		"GET",
		path,
		httpmock.NewStringResponder(200, responsePage1))

	path = "https://prices.azure.com:443/api/retail/prices?$filter=armRegionName%20eq%20%27eastus%27%20and%20serviceName%20eq%20%27Virtual%20Machines%27%20and%20priceType%20eq%20%27Consumption%27%20and%20endswith%28skuName%2C%20%27Low%20Priority%27%29%20eq%20false%20and%20endswith%28skuName%2C%20%27Spot%27%29%20eq%20false%20and%20endswith%28ProductName%2C%20%27Windows%27%29%20eq%20false&$skip=100"
	httpmock.RegisterResponder(
		"GET",
		path,
		httpmock.NewStringResponder(200, responsePage2))
}
