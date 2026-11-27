---
page_title: "pipecatcloud_agent Resource"
description: "Manages a Pipecat Cloud agent and its desired deployment."
---

# pipecatcloud_agent (Resource)

Import an existing agent by its name, or create one using an image or a successful Pipecat Cloud Build ID. The provider waits for the requested deployment to become ready.

```terraform
resource "pipecatcloud_agent" "example" {
  name       = "my-agent"
  image      = "example/voice-agent:1.0"
  min_agents = 0
  max_agents = 5
}
```

## Arguments

- `name` is required. Changing the name replaces the resource.
- `image` and `build_id` are optional. Specify one when creating an agent.
- `region` sets the region for new deployments. Changing it replaces the resource.
- `profile` and `architecture` set the compute profile and CPU architecture. Explicit `cpu` and `memory` are available in self-hosted regions and are mutually exclusive with `profile`.
- `min_agents` and `max_agents` set the scaling limits.
- `krisp_audio_filter` accepts `tel`, `pro`, or an empty string to disable it.
- `secret_sets` accepts a set containing one runtime Secret Set name. Use an empty set to detach it.
- `image_pull_secret_set` names the container registry credentials set. Use an empty string to detach it.
- `max_session_duration_seconds` sets the maximum session duration in seconds.
- `rollout_revision` is a non-sensitive label. Change it to request another deployment.

`deployment_id` reports the requested deployment ID. A Cloud Build deployment may expose its build ID in place of an image.

## Import

```sh
terraform import pipecatcloud_agent.example my-agent
```
