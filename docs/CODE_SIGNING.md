# Code signing policy

**Status: Windows releases are not yet signed through SignPath.** We are seeking
Foundation sponsorship. The following attribution applies only once approved
and signing is active: Free code signing provided by [SignPath.io](https://signpath.io),
certificate by [SignPath Foundation](https://signpath.org).

Under this policy, official release binaries are built only by GitHub Actions
from tagged source in the [public repository](https://github.com/FtlC-ian/expert-amp-server).
This is not a claim about older releases. The [release workflow](../.github/workflows/release.yml)
creates a draft for human review, not an automatic publication.

- **Author, reviewer and signing approver:** Ian Ferrell. External contributions
  are reviewed via pull requests. Every signing request requires manual approval.
- **Apple signing:** When configured, the macOS arm64 server is signed with Apple Developer ID Application and notarized before hashing. See [signing setup and verification](release/SIGNING_SETUP.md).
- **SignPath scope:** the Windows x64 server executable and its Inno Setup installer.
  Sign the server first, package that exact signed executable, then sign the installer.
  Linux and macOS binaries, the example configuration and the systemd unit are
  covered by checksums and build provenance, not Windows signatures.
- [Privacy policy](PRIVACY.md)

## Verify a release

Download the eight assets and `SHA256SUMS` from the same release into an empty
folder. With GitHub CLI installed, run from that folder (Bash):

```bash
read -r -p "Expected release tag (including v): " tag
for file in SHA256SUMS expert-amp-server_* config.example.json expert-amp-server.service; do
  gh attestation verify "$file" --repo FtlC-ian/expert-amp-server \
    --signer-workflow FtlC-ian/expert-amp-server/.github/workflows/release.yml \
    --source-ref "refs/tags/$tag" || exit 1
done
sha256sum --check SHA256SUMS  # macOS: shasum -a 256 --check SHA256SUMS
```

Check the workflow and source tag in the verification output against the release
you intended to download. Checksums alone do not identify the builder. For future
signed Windows releases also check **Properties → Digital Signatures** on both
files for a valid SignPath Foundation signature. Do not treat a missing signature
as successful verification. Earlier releases may lack attestations.

## Maintainers: enabling signing after approval

Keep both signing stages disabled until the [Foundation requirements](https://signpath.org/terms.html)
are met, including MFA, matching enforced product name/version metadata on both
files and installer privacy disclosure and opt-out. Restrict release tags and the
signing environment to trusted maintainers. Configure the SignPath GitHub integration.

At each marked stage use `signpath/github-action-submit-signing-request` pinned
to a reviewed full commit SHA. Set `organization-id`, `project-slug` and
`signing-policy-slug` from the approved project, `api-token` from the protected
`SIGNPATH_API_TOKEN` environment secret, and the appropriate
`artifact-configuration-slug` for each file. Grant signing jobs `actions: read`
for artifact access. Set `wait-for-completion: true` and download to a clean
`output-artifact-directory`. Require the expected filename, valid Authenticode
signature and expected publisher before using either result; fail on rejection,
timeout or missing output. Never fall back to unsigned input.

1. Pass `needs.build.outputs.windows_id` (from `steps.windows.outputs.artifact-id`) as
   `github-artifact-id` instead of downloading unsigned input in the installer
   job. Place only the verified signed server in `dist` under its original name.
2. Run Inno, then upload just the installer as a new intermediate artifact outside
   the `release-*` naming pattern. Submit `steps.setup.outputs.artifact-id` and replace only the installer
   with the verified signed result. Stage both final files for hashing and
   attestation. Check the installed executable against the standalone file before
   publishing the draft.
