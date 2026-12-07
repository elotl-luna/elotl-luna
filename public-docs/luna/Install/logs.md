---
title: Sending Logs to a Loki service
description: Sending Elotl Luna Logs to a Loki service
---
# Sending Logs to a Loki service

Luna can be configured to send operational logs from `luna-manager` and `luna-webhook` to a log storage service of your choice using an [OpenTelemetry](https://opentelemetry.io/) collector
running as a sidecar. The collector sends the logs over OTLP/gRPC with TLS, so any OTLP receiver works, such as an OpenTelemetry Collector in front of Loki.

The logs contain operational and diagnostic information only and do not include private or user workload data.

Log forwarding is off by default. To turn it on, set the Helm value `telemetry` to `true` and `telemetryEndpoint` to the `host:port` of your OTLP receiver during deployment:

```bash
./deploy.sh --name <cluster-name> ... --additional-helm-values '--set telemetry=true --set telemetryEndpoint=otlp.example.com:443'
```
