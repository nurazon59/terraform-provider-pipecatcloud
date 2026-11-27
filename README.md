# Terraform Provider for Pipecat Cloud

A community-maintained Terraform provider for Pipecat Cloud. Import existing agents, compare deployment settings, and manage agents and runtime secrets with Terraform.

## Install

Terraform 1.14 or later discovers published versions of `nurazon59/pipecatcloud` through the Terraform Registry. Once the first signed release is listed, use this declaration and run `terraform init`.

```hcl
terraform {
  required_providers {
    pipecatcloud = {
      source  = "nurazon59/pipecatcloud"
      version = "~> 0.1"
    }
  }
}
```

### Install from source

To install a GitHub tag directly, use Go 1.26 or later and a POSIX shell on Linux or macOS. These commands place the built provider in Terraform's local filesystem mirror.

```sh
version=0.1.0
platform="$(go env GOOS)_$(go env GOARCH)"
mirror="$HOME/.terraform.d/plugins"
provider_dir="$mirror/registry.terraform.io/nurazon59/pipecatcloud/$version/$platform"
mkdir -p "$provider_dir"
GOBIN="$provider_dir" go install "github.com/nurazon59/terraform-provider-pipecatcloud@v$version"
mv "$provider_dir/terraform-provider-pipecatcloud" "$provider_dir/terraform-provider-pipecatcloud_v$version"
```

Terraform discovers this mirror automatically with its default CLI configuration. If your configuration already has a `provider_installation` block, add the mirror there and exclude this provider from the `direct` method. Use an absolute path for the mirror.

```hcl
provider_installation {
  filesystem_mirror {
    path    = "/absolute/path/to/.terraform.d/plugins"
    include = ["registry.terraform.io/nurazon59/pipecatcloud"]
  }
  direct {
    exclude = ["registry.terraform.io/nurazon59/pipecatcloud"]
  }
}
```

## Import an existing agent and run a plan

Clone the repository and open the [import example](examples/import-agent/main.tf).

```sh
git clone https://github.com/nurazon59/terraform-provider-pipecatcloud.git
cd terraform-provider-pipecatcloud/examples/import-agent
```

Supply a Pipecat Cloud Private API key through the `PCC_API_KEY` environment variable. For agent reads you can also use an existing Pipecat CLI login by setting `PCC_CLI_PATH` to the CLI executable. A Private API key, when supplied, takes precedence over CLI login for agent reads and is required for resource writes.

```sh
export TF_VAR_agent_name=your-existing-agent
terraform init
terraform import pipecatcloud_agent.existing "$TF_VAR_agent_name"
terraform state show pipecatcloud_agent.existing
terraform plan
```

The example takes its initial settings from the imported agent, so the first plan should show no changes. Add a setting such as `max_agents` to the resource to compare it with the live value. Import refreshes the agent and writes Terraform state. The example protects the agent against deletion and replacement while its resource block remains in the configuration.

To create a new agent, configure `image` or `build_id`. The agent resource also manages region, scaling, profile, Krisp, secret attachments and session duration. Changing `rollout_revision` to a new value forces a redeploy. A Cloud Build deployment may only expose its build ID in state.

## Manage runtime secrets

`pipecatcloud_secret_set` supports two sources:

- [Environment variables](examples/secret-set/main.tf). Map each runtime key to a variable in the process running Terraform. Set a non-sensitive `revision` and increment it when the upstream values change.
- [Google Secret Manager](examples/gcp-secret-set/main.tf). Map each runtime key to an explicit numeric secret version. Configure Application Default Credentials with `secretmanager.versions.access` permission on the referenced secrets.

The provider gets secret values during apply. HCL, plans, and state carry the references and key names. Pipecat Cloud returns metadata and key names, so Terraform cannot detect value-only changes made directly in Pipecat Cloud. Removing a key from the map removes it from the managed set. After syncing updated values, redeploy any agent that should use them.

To import a managed set, use `region/name` as its import ID, for example `us-west/example-agent-runtime`. The next apply uses the configured sources to sync the set. Terraform holds the source references, and Pipecat Cloud holds the deployed values.

## API and CLI operations

The installed binary includes an operation catalog. Set `provider_bin` to the executable installed by Terraform or built from source. It prints API responses to standard output, which can include logs or session credentials.

```sh
"$provider_bin" api list
"$provider_bin" api agent_get \
  --path agent=your-existing-agent
```

`--path key=value` and `--query key=value` can be repeated. With `--body`, the command reads its payload from standard input. The public session API uses `PCC_PUBLIC_API_KEY`; management operations use `PCC_API_KEY`. The `cloud` subcommand delegates to the installed Pipecat CLI for operations that require its login.

Use `pipecatcloud_api_call` or `pipecatcloud_cli_call` for explicit Terraform Actions. Actions report success or failure and discard the response body. Supply sensitive API request bodies through an environment variable instead of Terraform configuration.

```hcl
action "pipecatcloud_api_call" "redeploy" {
  config {
    operation                 = "agent_update"
    path_parameters           = { agent = "your-existing-agent" }
    body_environment_variable = "PCC_REDEPLOY_REQUEST"
  }
}
```

Set `PCC_REDEPLOY_REQUEST` to `{"forceRedeploy":true}` in the execution environment and run `terraform apply -invoke=action.pipecatcloud_api_call.redeploy` to request the redeploy. Use resource settings for configuration that Terraform should reconcile, and Actions for explicitly triggered operations.

## Development and testing

```sh
go test ./...
go vet ./...
PIPECATCLOUD_TERRAFORM_TEST=1 go test -v ./...
```

The Terraform integration test requires the CLI on `PATH`. It installs the provider in an isolated mirror and uses local HTTP fixtures for Pipecat Cloud and Google Secret Manager. It exercises import, plan, create, update and destroy without cloud credentials. CI runs the same integration test.

See [Releasing](RELEASING.md) for signed builds and Terraform Registry registration.

## License

[MIT](LICENSE)
