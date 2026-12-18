# Release signing setup (maintainer only)

The [release workflow](../../.github/workflows/release.yml) runs on `v*` tag
pushes, never on pull requests. Its Apple signing job uses a separate hosted
Apple Silicon runner with no source checkout. The Windows installer job uses
the same `release` environment for the future [SignPath stages](../CODE_SIGNING.md).
The two jobs may need separate deployment approvals. Neither approval publishes
the draft. Do not approve a run until you have reviewed its **tagged commit**,
including the workflow, packaging scripts and action pins.

## Protect the public repository first

Ian, before adding any secrets:

1. In **Settings → Rules → Rulesets**, create an active tag ruleset targeting
   `v*`. Restrict creations, updates and deletions. Give only Ian bypass rights
   (a sole-member team where available; use repository admin only if Ian is the
   only admin). Confirm other writers cannot create or move release tags.
2. In **Settings → Environments**, create `release`. Require Ian as reviewer.
   If Ian pushes and approves tags himself, leave **Prevent self-review** off.
   Disable administrator bypass of deployment protection. Under deployment
   branches and tags choose selected branches and tags, add a **tag** rule
   `v*` and no branches. Do not rely on an automatically created environment.
3. Store signing secrets **only** as environment secrets here. Do not use
   repository or organization secrets, PR jobs, caches or workflow artifacts.
   Check the environment gate with an unsigned release before adding keys.
   With all five values absent the job warns and skips Apple signing. A partial
   configuration, signing error or non-Accepted notarization blocks the draft.
   After the first signed run, in **Settings → Secrets and variables → Actions →
   Variables** set the repository variable `REQUIRE_MACOS_SIGNING` to `true`.
   This blocks unsigned releases even if all five secrets are later removed.

## Developer ID Application certificate

Use a private, local Bash session on the M6 with tracing and session recording
off. Keep this folder outside synced storage, backups and source control. Do not
repeat key generation over an existing identity. Use FileVault and protect the
machine. Only the CSR goes to Apple; the private key never leaves this machine
except inside the encrypted PKCS#12 sent directly to the environment secret.
`-nodes` leaves the local key unencrypted. Never make an unencrypted backup or
sync it. If the M6 or key is lost, revoke and reissue the certificate with a
fresh key; GitHub secrets cannot be retrieved as backups.

```bash
set +x
set -euo pipefail
umask 077
mkdir -p "$HOME/.config/eas-signing"
cd "$HOME/.config/eas-signing"
chmod 700 .
test ! -e developer-id.key
openssl req -new -newkey rsa:2048 -nodes -keyout developer-id.key -out developer-id.csr
chmod 600 developer-id.key
```

Enter Ian's Apple Developer account details when prompted. At
[Certificates, Identifiers & Profiles](https://developer.apple.com/account/resources/certificates/list),
create **Developer ID Application** (not Apple Distribution or Developer ID
Installer), upload `developer-id.csr` and save the downloaded certificate here
as `developer-id.cer`. Use the Account Holder role if required. Check the
subject, team, issuer and validity dates. Ensure the corresponding Developer ID
intermediate is included in the bundle: download `DeveloperIDG2CA.cer` from
[Apple PKI](https://www.apple.com/certificateauthority/), convert it with
`/usr/bin/openssl x509 -inform DER -in DeveloperIDG2CA.cer -out developer-id-ca.pem`
into this folder, and confirm its Subject Key Identifier equals the certificate's
Authority Key Identifier (current Developer ID certificates are issued by G2).

Use `/usr/bin/openssl` (Apple LibreSSL) for PKCS#12. Homebrew OpenSSL 3+
may require `-legacy` to avoid a MAC verification failure on import. Do not
add that flag to LibreSSL. The commands below test the exact encrypted bundle
in a throwaway keychain before uploading it. Run in the same directory, with
GitHub CLI authenticated as Ian to the public repo:

```bash
set +x
set -euo pipefail
umask 077
repo=FtlC-ian/expert-amp-server
openssl x509 -inform DER -in developer-id.cer -out developer-id.pem
openssl x509 -in developer-id.pem -noout -subject -issuer -dates
(
  tmp=$(mktemp -d)
  kc="$tmp/preflight.keychain-db"
  trap 'security delete-keychain "$kc" >/dev/null 2>&1 || true; rm -rf "$tmp"' EXIT
  pass=$(/usr/bin/openssl rand -hex 32)
  bundle=$(printf '%s\n' "$pass" | /usr/bin/openssl pkcs12 -export -inkey developer-id.key \
    -in developer-id.pem -certfile developer-id-ca.pem -passout stdin | base64 | tr -d '\r\n')
  security create-keychain -p "$pass" "$kc"
  security unlock-keychain -p "$pass" "$kc"
  printf '%s' "$bundle" | base64 -D > "$tmp/bundle.p12"
  security import "$tmp/bundle.p12" -f pkcs12 -k "$kc" -P "$pass" -T /usr/bin/codesign
  rm -f "$tmp/bundle.p12"
  # Without -v: strict validation needs the keychain in the search list (the
  # workflow adds it on the ephemeral runner). Presence of the identity is the check.
  security find-identity -p codesigning "$kc" | grep '"Developer ID Application: '
  printf '%s' "$bundle" | gh secret set MACOS_DEVELOPER_ID_P12_BASE64 --env release --repo "$repo"
  unset bundle
  printf '%s' "$pass" | gh secret set MACOS_DEVELOPER_ID_P12_PASSWORD --env release --repo "$repo"
  unset pass
)
```

Do not insert `tee`, print the password, or save the `.p12`. If interrupted,
regenerate and replace both secrets together before approving any runs.

## App Store Connect team key

In **App Store Connect → Users and Access → Integrations → App Store Connect
API**, request access if necessary, then create a dedicated **team** key with
**Developer** access for notarization. Record the Key ID and Issuer ID. Download
the one-time `.p8` directly into the protected folder as `notary.p8`. Avoid
personal keys: the workflow supplies an issuer ID. Continue in the same shell:

```bash
chmod 600 notary.p8
base64 < notary.p8 | tr -d '\r\n' | gh secret set APPLE_API_KEY_P8_BASE64 --env release --repo "$repo"
read -r -p 'Key ID: ' kid
read -r -p 'Issuer ID: ' issuer
printf '%s' "$kid" | gh secret set APPLE_API_KEY_ID --env release --repo "$repo"
printf '%s' "$issuer" | gh secret set APPLE_API_ISSUER_ID --env release --repo "$repo"
unset kid issuer
gh secret list --env release --repo "$repo"
rm notary.p8
```

After successful upload, delete the local `.p8` as above and remove stray
downloads. If needed later, revoke and create a new API key. Do not paste
keys or base64 into chat, command arguments or issue comments.

## Review and recovery

The signing job imports the certificate into a temporary keychain, signs with
hardened runtime and a secure timestamp, verifies the signature, then submits a
ZIP containing the executable to Apple. Only the original signed Mach-O goes
into the release, not the ZIP. A bare Mach-O **cannot be stapled**; Gatekeeper
needs online access to retrieve the notarization ticket on first assessment.
Check the workflow's notarization result and the downloaded draft on a clean,
online Mac. Compare the team and Developer ID with Ian's certificate:

```bash
file=./expert-amp-server_v0.5.3_darwin_arm64  # substitute the actual release
chmod +x "$file"
codesign --verify --strict --verbose=2 "$file"
codesign --display --verbose=4 "$file"
spctl --assess --type execute --verbose=4 "$file"
```

Also [verify the checksums and provenance](../CODE_SIGNING.md). Do not publish
an unsigned build as signed. On suspected exposure stop approvals, cancel runs,
remove affected environment secrets and audit tags, logs, releases and signing
history. Revoke the API key in App Store Connect. For a compromised Developer ID
key contact [Apple Developer Support](https://developer.apple.com/support/)
immediately for certificate revocation; do not just delete the local key.
Notify SignPath and revoke affected tokens if applicable. Warn users about
affected versions, generate fresh keys and reissue reviewed builds under new tags.

**Optional phase 2:** [public issue 56, item 4](https://github.com/FtlC-ian/expert-amp-server/issues/56)
could add a signed, notarized and stapled `.pkg` installing the signed executable
and a launchd plist. It needs a separate **Developer ID Installer** certificate.
This workflow does not build a package or install a service on macOS.
