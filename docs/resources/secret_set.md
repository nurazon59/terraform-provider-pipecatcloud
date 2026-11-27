---
page_title: "pipecatcloud_secret_set Resource"
description: "Syncs runtime secrets from environment variables or Google Secret Manager."
---

# pipecatcloud_secret_set (Resource)

The provider reads values at apply time. Terraform stores source references, key names, and status. Pipecat Cloud exposes key names, so a value-only edit made outside Terraform cannot be detected during refresh.

```terraform
resource "pipecatcloud_secret_set" "example" {
  name   = "my-agent-runtime"
  region = "us-west"

  environment_variables = {
    VOICE_API_KEY = "EXAMPLE_VOICE_API_KEY"
  }
  revision = "1"
}
```

## Arguments

- `name` and `region` are required. Changing either one replaces the resource.
- `environment_variables` maps runtime keys to variables in the Terraform process. It requires `revision`.
- `source_versions` maps runtime keys to fully qualified Google Secret Manager references with numeric versions. The provider uses Application Default Credentials.
- `revision` is a non-sensitive label. Change it to sync updated values from the environment or resync pinned versions.

Choose one source map. If a key is removed from that map, Terraform removes the key from the set. The resource exports `key_names` and `status`.

## Import

```sh
terraform import pipecatcloud_secret_set.example us-west/my-agent-runtime
```
