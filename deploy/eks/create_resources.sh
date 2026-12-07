#!/usr/bin/env bash
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

#
# Usage: create_resource.sh cluster_name aws_region namespace
#
readonly cluster_name=${1}
readonly aws_region=${2}
readonly namespace=${3}
readonly service_account_prefix=${4}
readonly helm_initial_values_filename=${5}

: \
  ${DOCKER_USERNAME:="@@DOCKER_PULL_USERNAME@@"} \
  ${DOCKER_PASSWORD:="@@DOCKER_PULL_PASSWORD@@"} \
  ${LUNA_MANAGER_REPO:="docker.io/elotl/luna"} \
  ${LUNA_WEBHOOK_REPO:="docker.io/elotl/luna-admission-webhook"}

# The release packaging (package_luna.sh) fills in these defaults with the
# read-only customer pull credentials. From a source checkout, set
# DOCKER_USERNAME and DOCKER_PASSWORD in the environment, and DOCKER_SERVER for
# a registry other than docker.io.
case "${DOCKER_USERNAME}${DOCKER_PASSWORD}" in
  ""|*@@DOCKER_PULL_*)
    echo "ERROR: DOCKER_USERNAME and DOCKER_PASSWORD must be set" >&2
    exit 1
    ;;
esac

function create_docker_secret() {
    kubectl create secret docker-registry -n "$namespace" dockerhub \
        --docker-server="${DOCKER_SERVER:-docker.io}" \
        --docker-username="$DOCKER_USERNAME" \
        --docker-password="$DOCKER_PASSWORD" \
        --dry-run=client -o yaml | kubectl apply -f -
}

die() {
    if [ -z "$*" ]
    then
        echo FAIL
    else
        echo FAIL "$*"
    fi
    exit 1
}

_aws() {
    env AWS_PAGER= aws --region="$aws_region" "$@"
}

_eksctl() {
  eksctl --region="$aws_region" "$@"
}

get_policy_arn_from_name() {
  _aws iam list-policies --query 'Policies[*].[PolicyName,Arn]' --output text |
    grep "$1" |
    awk '{ print $2 }'
}

function setup_namespace () {
    output="$(kubectl get namespace "$namespace" 2>&1)"
    if [[ $? -ne 0 ]] ; then
        echo "Creating cluster namespace $namespace"
        kubectl create namespace "$namespace"
    fi
}

oidc_provider_url="$(
  _aws eks describe-cluster \
    --name "$cluster_name" \
    --query 'cluster.identity.oidc.issuer' \
    --output text || die
)"
readonly oidc_provider_url
readonly oidc_provider_base=${oidc_provider_url#https://}
oidc_provider_arn=$(
  _aws iam list-open-id-connect-providers --output text |
  grep "$oidc_provider_base" |
  cut -f 2
)

if [ -z "$oidc_provider_arn" ]
then
    # Verify eksctl is installed
    if [ -z "$(command -v eksctl)" ]
    then
        echo 'ERROR: eksctl not found. Install eksctl and re-run this script.'
        exit 1
    fi

    printf "IAM OpenID connect provider not found; creating one for %s...\n" "$cluster_name" > /dev/stderr
    _eksctl utils associate-iam-oidc-provider --cluster "$cluster_name" --approve || die
    oidc_provider_arn=$(
      _aws iam list-open-id-connect-providers --output text |
      grep "$oidc_provider_base" |
      cut -f 2
    )
    if [ -z "$oidc_provider_arn" ]
    then
		die 'Empty OpenID provider ARN'
    fi
fi

_aws ec2 describe-instances \
  --filter 'Name=instance-state-name,Values=running' \
  "Name=tag:kubernetes.io/cluster/${cluster_name},Values=owned" \
  --query 'Reservations[].Instances[].SecurityGroups[*].GroupId' \
  --output text |
sed 's/\t/\n/g'| sort -u | while read -r sg_id
do
    printf 'Tagging %s\n' "$sg_id" > /dev/stderr
    _aws ec2 create-tags \
      --resources "$sg_id" \
      --tags "Key=elotl.co/nodeless-cluster/name,Value=${cluster_name}" || die
done

tmpdir=$(mktemp -d)
readonly tmpdir
readonly oidc_assume_role_policy="$tmpdir/oidc_assume_role_policy.json"
cat <<EOF > "$oidc_assume_role_policy"
{
    "Version": "2012-10-17",
    "Statement": [
        {
            "Sid": "",
            "Effect": "Allow",
            "Principal": {
                "Federated": "${oidc_provider_arn}"
            },
            "Action": "sts:AssumeRoleWithWebIdentity",
            "Condition": {
                "StringLike": {
                    "${oidc_provider_base}:sub": "system:serviceaccount:${namespace}:${service_account_prefix}-manager"
                }
            }
        }
    ]
}
EOF

set +e
readonly create_policy_stderr="$tmpdir/create_policy.stderr"
readonly policy_name="$cluster_name-$namespace-LunaAssumeRoleWithWebIdentity"
readonly create_role_stderr="$tmpdir/create_role.stderr"
readonly role_name="$cluster_name-$namespace-node_manager"

policy_arn=$(get_policy_arn_from_name "$policy_name")

if [ -n "$policy_arn" ]
then
  _aws iam detach-role-policy \
    --role-name "$role_name" \
    --policy-arn "$policy_arn" || true
  _aws iam delete-role --role-name "$role_name" || true
  _aws iam delete-policy --policy-arn "$policy_arn" || true
fi

_aws iam create-policy \
  --policy-name "$policy_name" \
  --policy-document "file://role_policy.json" \
  --output text \
  2>"$create_policy_stderr"

_aws iam create-role \
  --role-name "$role_name" \
  --assume-role-policy-document "file://$oidc_assume_role_policy" \
  --tags 'Key=ServiceAccountName,Value=elotl-luna-manager' \
  --output text \
  2>"$create_role_stderr"

policy_arn=$(get_policy_arn_from_name "$policy_name")

_aws iam attach-role-policy \
  --role-name "$role_name" \
  --policy-arn "$policy_arn"

# Create helm values file
role_arn=$(
  _aws iam get-role --role-name "$role_name" --query 'Role.Arn' --output text
)
readonly role_arn

setup_namespace
create_docker_secret

cat <<EOF > "$helm_initial_values_filename"
cloudProvider: aws
clusterID: ${cluster_name}
aws:
  lunaManagerRoleArn: ${role_arn}
  clusterLocation: ${aws_region}
imagePullSecretName: dockerhub
imageRepo: ${LUNA_MANAGER_REPO}
webhookRepo: ${LUNA_WEBHOOK_REPO}
serviceAccount:
  prefix: ${service_account_prefix}
EOF

echo "all resources created"
