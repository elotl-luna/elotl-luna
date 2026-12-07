# Node Manager

## Deploy a dev version onto EKS

1. Cleanup: `make clean`
2. Build images: `make luna-images`
3. Push images: `make push-luna-images`
4. Create tarball: `make package-luna`
5. Decompress: `tar -xvzf luna-< ... >.tar.gz`
6. Open tarball: `cd luna-< ... >/eks`
7. Deploy luna: `./deploy.sh <cluster name> <region> --set imageRepo=ghcr.io/elotl-luna/luna-dev --set webhookRepo=ghcr.io/elotl-luna/luna-admission-webhook-dev`

## Build and run locally

Follow the above step

1. Scale down luna manager: `kubectl -n elotl scale deployment elotl-luna-manager --replicas=0`
2. Build manager: `make luna-manager`
3. Run manager:
   1. Set namespace: `export POD_NAMESPACE=elotl`
   2. Set cluster id: `export CLUSTER_ID=<cluster id>`
   3. Get instance profile `export INSTANCE_PROFILE=$(aws ec2 describe-instances --filter 'Name=instance-state-name,Values=running' --filter "Name=tag:kubernetes.io/cluster/$CLUSTER_ID,Values=owned" --query 'Reservations[0].Instances[0].IamInstanceProfile.Arn' --output text | sed 's#arn:aws:iam::[0-9]*:instance-profile\/##')`
   4. Run: `./luna-manager --kubeconfig ~/.kube/config --cluster-id $CLUSTER_ID --node-instance-profile $INSTANCE_PROFILE`

## Deploy onto GCP GKE

### Setup API Credentials

In order to allow luna manager communicate with GCP API we need to setup credentials. For applications running in GKE the preferred way is to setup Workload Identity. It can be done by following these [instructions](https://cloud.google.com/kubernetes-engine/docs/how-to/workload-identity).

#### Remark

For GCP environments with a single project, `PROJECT_ID` is equal to `GSA_PROJECT`.
