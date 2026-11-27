terraform {
  required_version = ">= 1.14.0"

  required_providers {
    pipecatcloud = {
      source  = "nurazon59/pipecatcloud"
      version = "~> 0.1"
    }
  }
}

resource "pipecatcloud_secret_set" "runtime" {
  name   = "example-agent-runtime-gcp"
  region = "us-west"

  source_versions = {
    VOICE_API_KEY = "projects/example-project/secrets/voice-api-key/versions/1"
  }

  lifecycle {
    prevent_destroy = true
  }
}
