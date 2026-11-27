terraform {
  required_version = ">= 1.14.0"

  required_providers {
    pipecatcloud = {
      source  = "nurazon59/pipecatcloud"
      version = "~> 0.1"
    }
  }
}

variable "agent_name" {
  type        = string
  description = "Name of an existing Pipecat Cloud agent in the authenticated workspace."
}

resource "pipecatcloud_agent" "existing" {
  name = var.agent_name

  lifecycle {
    prevent_destroy = true
  }
}
