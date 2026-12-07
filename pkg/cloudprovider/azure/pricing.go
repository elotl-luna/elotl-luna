// Copyright The Luna Authors
// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"k8s.io/klog/v2"
)

const (
	BaseURL = "https://prices.azure.com/api/retail/prices"
)

type RetailPricePage struct {
	BillingCurrency    string                `json:"BillingCurrency"`
	CustomerEntityID   string                `json:"CustomerEntityId"`
	CustomerEntityType string                `json:"CustomerEntityType"`
	Items              []RetailPricePageItem `json:"Items"`
	NextPageLink       string                `json:"NextPageLink"`
	Count              int                   `json:"Count"`
}

type RetailPricePageItem struct {
	CurrencyCode         string    `json:"currencyCode"`
	TierMinimumUnits     float64   `json:"tierMinimumUnits"`
	RetailPrice          float64   `json:"retailPrice"`
	UnitPrice            float64   `json:"unitPrice"`
	ArmRegionName        string    `json:"armRegionName"`
	Location             string    `json:"location"`
	EffectiveStartDate   time.Time `json:"effectiveStartDate"`
	MeterID              string    `json:"meterId"`
	MeterName            string    `json:"meterName"`
	ProductID            string    `json:"productId"`
	SkuID                string    `json:"skuId"`
	ProductName          string    `json:"productName"`
	SkuName              string    `json:"skuName"`
	ServiceName          string    `json:"serviceName"`
	ServiceID            string    `json:"serviceId"`
	ServiceFamily        string    `json:"serviceFamily"`
	UnitOfMeasure        string    `json:"unitOfMeasure"`
	Type                 string    `json:"type"`
	IsPrimaryMeterRegion bool      `json:"isPrimaryMeterRegion"`
	ArmSkuName           string    `json:"armSkuName"`
	EffectiveEndDate     time.Time `json:"effectiveEndDate,omitempty"`
	ReservationTerm      string    `json:"reservationTerm,omitempty"`
}

type PriceFilters struct {
	ArmRegionName        string
	ServiceName          string
	PriceType            string
	ExcludeLowPriority   bool
	ExcludeSpotVMs       bool
	ExcludeWindows       bool
	ExcludeBasic         bool
	ExcludeCloudServices bool
}

type Client struct {
	BaseURL    string
	HTTPClient *http.Client
}

func NewClient() *Client {
	return &Client{
		BaseURL: BaseURL,
		HTTPClient: &http.Client{
			Timeout: HTTPTimeout,
		},
	}
}

func (c *Client) GetPrices(filters *PriceFilters) (*[]RetailPricePageItem, error) {
	params := c.buildFilters(filters)
	url := fmt.Sprintf("%s%s", c.BaseURL, params)

	klog.V(3).Infof("Getting node type prices using url %s...", url)
	var allItems []RetailPricePageItem
	for url != "" {
		page, err := c.getPricesPage(url)
		if err != nil {
			klog.Errorf("Unable to download price from %s: %s", url, err)
			return nil, err
		}
		klog.V(4).Infof("%d pricing items fetched", len(page.Items))
		allItems = append(allItems, page.Items...)
		url = page.NextPageLink
	}
	if len(allItems) == 0 {
		return nil, fmt.Errorf("no prices returned from url %s", url)
	}
	klog.V(2).Infof("%d node type price(s) loaded", len(allItems))
	return &allItems, nil
}

func (c *Client) getPricesPage(path string) (*RetailPricePage, error) {
	resp, err := c.HTTPClient.Get(path)
	if err != nil {
		return nil, err
	}

	if resp.Body != nil {
		defer resp.Body.Close()
	}

	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, err
	}

	page := RetailPricePage{}
	jsonErr := json.Unmarshal(body, &page)
	if jsonErr != nil {
		return nil, jsonErr
	}
	return &page, nil
}

func (c *Client) buildFilters(filters *PriceFilters) string {
	var filterList []string

	if filters.ArmRegionName != "" {
		filter := fmt.Sprintf("armRegionName eq '%s'", filters.ArmRegionName)
		filterList = append(filterList, filter)
	}
	if filters.ServiceName != "" {
		filter := fmt.Sprintf("serviceName eq '%s'", filters.ServiceName)
		filterList = append(filterList, filter)
	}
	if filters.PriceType != "" {
		filter := fmt.Sprintf("priceType eq '%s'", filters.PriceType)
		filterList = append(filterList, filter)
	}
	if filters.ServiceName != "" {
		filter := fmt.Sprintf("serviceName eq '%s'", filters.ServiceName)
		filterList = append(filterList, filter)
	}
	if filters.ExcludeLowPriority {
		filterList = append(filterList, "endswith(skuName, 'Low Priority') eq false")
	}
	if filters.ExcludeSpotVMs {
		filterList = append(filterList, "endswith(skuName, 'Spot') eq false")
	}
	if filters.ExcludeWindows {
		filterList = append(filterList, "endswith(ProductName, 'Windows') eq false")
	}
	if filters.ExcludeBasic {
		filterList = append(filterList, "endswith(ProductName, 'Basic') eq false")
	}
	if filters.ExcludeCloudServices {
		filterList = append(filterList, "endswith(ProductName, 'Services') eq false")
	}

	if len(filterList) == 0 {
		return ""
	}
	return "?$filter=" + url.QueryEscape(strings.Join(filterList, " and "))
}

func GetPricelist(location string) (*[]RetailPricePageItem, error) {
	c := NewClient()
	priceFilters := PriceFilters{
		ArmRegionName:        location,
		ServiceName:          "Virtual Machines",
		PriceType:            "Consumption",
		ExcludeLowPriority:   true,
		ExcludeSpotVMs:       false,
		ExcludeWindows:       true,
		ExcludeBasic:         true, // obsolete tier being retired
		ExcludeCloudServices: true, // upsell tier Cloud Services or CloudServices
	}
	pricingList, err := c.GetPrices(&priceFilters)
	if err != nil {
		klog.Errorf("Unable to get prices from %s: %s", location, err)
		return nil, err
	}
	return pricingList, nil
}
