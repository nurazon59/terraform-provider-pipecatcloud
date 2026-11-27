# Release the provider

Push a new version tag from a commit with passing CI. The [Release workflow](.github/workflows/release.yml) builds archives for Linux, macOS, and Windows on AMD64 and ARM64. It signs the SHA-256 checksums, verifies the signature and checksums, and publishes the artifacts to GitHub Releases.

```sh
git tag -a v0.1.1 -m v0.1.1
git push origin refs/tags/v0.1.1
```

The workflow uses the repository's `RELEASE_GPG_PRIVATE_KEY` and `RELEASE_GPG_PASSPHRASE` Actions secrets. It selects the signing key by the fingerprint of the [public key](keys/registry-signing-key.asc) checked into this repository.

For first-time registration, sign in to Terraform Registry as the repository owner. Under **User Settings → Signing Keys**, add the public key to the `nurazon59` namespace. Then select **Publish → Provider** and choose `nurazon59/terraform-provider-pipecatcloud`. Terraform Registry uses the GitHub release webhook to pick up subsequent signed versions. [HashiCorp publishing instructions](https://developer.hashicorp.com/terraform/registry/providers/publishing)

After registration, verify a release using `terraform init` in the import example with Terraform's direct installation method. Releases already downloaded from a local mirror may have different checksums because they were built locally. Use a fresh directory for the verification.
