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
  name   = "example-agent-runtime"
  region = "us-west"

  environment_variables = {
    VOICE_API_KEY = "EXAMPLE_VOICE_API_KEY"
  }
  revision = "1"

  lifecycle {
    prevent_destroy = true
  }
}
