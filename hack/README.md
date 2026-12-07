# Refreshing node types data

We use Go’s [embed](https://pkg.go.dev/embed) package to embed the JSON data files in luna-manager.

## AWS

Some regions are disabled to prevent accidentally creating resources there. These regions must be re-enabled before `cloudinfo` can fetch their data.

Run the script `aws_regions.sh` in a separate terminal to enable the regions and disable them after. This script may take 15 minutes to complete each step, enabling and disabling a region takes a long time.

Once all the regions are enabled:

1. Clone [cloudinfo](https://github.com/banzaicloud/cloudinfo)
2. Build binary `make build`
3. Run `./build/cloudinfo --provider-amazon` and wait about 10 minutes for the
   price to be scraped off the AWS API
4. In separate terminal, run `./hack/update_aws_pricing.sh`

Update the list of Arm instances in pkg/cloudprovider/aws/utils.go if necessary. To get the list of updated Arm instance types:

    $ aws ec2 --region us-east-1 describe-instance-types --output json \
        --filters=Name=processor-info.supported-architecture,Values=arm64 \
        --query='InstanceTypes[*].InstanceType' | \
        jq -r '.[]' | sed 's#\.\S\+$##' | sort -u

Also update the list of unsupported accelerator instances (AMD, Neuron, Intel, Qualcomm, FPGAs) in pkg/cloudprovider/aws/utils.go if necessary.

## GCP

Download the key file for the service account. This is required to authenticate
with cloudinfo:

    $ cd $HOME
    $ gcloud iam service-accounts keys create cloudinfo.gcloud.json --iam-account=cloudinfoSA@$GOOGLE_PROJECT.iam.gserviceaccount.com

Once the file is created, export the following environment variables:

    $ export GOOGLE_CREDENTIALS_FILE=$HOME/cloudinfo.gcloud.json
    $ export GOOGLE_PROJECT=<your-gcp-project-id>

Clone our [fork of cloudinfo](https://github.com/elotl/cloudinfo) and build it:

    $ git clone https://github.com/elotl/cloudinfo
    $ cd cloudinfo
    $ git switch fix/google_machine_type_per_zone
    $ make build
    $ mkdir generated

Run `./build/cloudinfo --provider-google` and wait for all the scrapping to complete. Copy generated files `generated/*` to `pkg/cloudprovider/gcp/data`.

# GCP GPU prices

You may have to re-authenticate with gcloud:

    $ gcloud auth application-default login

Then run the following:

    $ make generate-gke-gpu-pricing
