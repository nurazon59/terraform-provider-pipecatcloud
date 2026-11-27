---
page_title: "Provider: Pipecat Cloud"
description: "Manage Pipecat Cloud agents and runtime secret sets."
---

# Pipecat Cloud Provider

The community Pipecat Cloud provider manages agent deployments and runtime secret sets.

```terraform
terraform {
  required_providers {
    pipecatcloud = {
      source  = "nurazon59/pipecatcloud"
      version = "~> 0.1"
    }
  }
}
```

Use Terraform 1.14 or later. Supply a Pipecat Cloud Private API key in `PCC_API_KEY`. To read an agent using an existing Pipecat CLI login, set `PCC_CLI_PATH` to the CLI executable. The Private API key takes precedence when both are set.

See the [examples and development instructions](https://github.com/nurazon59/terraform-provider-pipecatcloud) for a complete import workflow and secret source options.
