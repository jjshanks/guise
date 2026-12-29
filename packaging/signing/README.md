# Code signing

`release.yml` signs `guise.exe` with
[Azure Artifact Signing](https://learn.microsoft.com/azure/artifact-signing/)
(formerly Trusted Signing). GitHub logs in to Azure with OIDC, so there is no
certificate file or client secret to store.

Until `AZURE_SIGNING_ACCOUNT` is set (step 5), releases are published unsigned and the
workflow prints a warning. After that, a signing failure stops the release.

## One-time setup

### 1. Azure account and identity check

Follow Microsoft's
[quickstart](https://learn.microsoft.com/azure/artifact-signing/quickstart):

1. Use a **paid** (pay-as-you-go) subscription; free, trial and sponsored ones are
   rejected. The billing account must be type **Individual**, and its legal name and
   address must match your government ID.
2. Register the `Microsoft.CodeSigning` resource provider and create an Artifact Signing
   account on the Basic plan. Billing starts when the account is created. Note its
   **endpoint** (e.g. `https://eus.codesigning.azure.net/`), which depends on the region.
3. Give yourself the **Artifact Signing Identity Verifier** role, then submit an
   **Individual / Public** identity validation in the portal. Microsoft quotes 1 to 30
   business days.
4. Once approved, create a **Public Trust** certificate profile. Your legal name, city,
   state and country are public in every signed binary. Leave the street address and
   postal code options off.

Individual developers must be in the US or Canada.

### 2. GitHub environment

Create the `release` environment and let only `v*` tags use it:

```powershell
'{"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}' |
  gh api -X PUT repos/jjshanks/guise/environments/release --input -
gh api -X POST repos/jjshanks/guise/environments/release/deployment-branch-policies -f name='v*' -f type=tag
```

### 3. App registration

In Microsoft Entra ID, create an app registration (e.g. `guise-release`). Under
**Certificates & secrets → Federated credentials**, add one for **GitHub Actions**:

| Field | Value |
|---|---|
| Organization / repository | `jjshanks` / `guise` |
| Entity type | Environment |
| Environment name | `release` |

The resulting subject must be exactly `repo:jjshanks/guise:environment:release`.
Do not create a client secret.

### 4. Signing permission

On the certificate profile (or the signing account), open **Access control (IAM)** and
give the app registration the **Artifact Signing Certificate Profile Signer** role. It
needs no other role.

### 5. GitHub variables

These are identifiers, not secrets. Set `AZURE_SIGNING_ACCOUNT` last, because it turns
signing on:

```powershell
gh variable set AZURE_TENANT_ID       --env release --body '<directory (tenant) id>'
gh variable set AZURE_CLIENT_ID       --env release --body '<application (client) id>'
gh variable set AZURE_SUBSCRIPTION_ID --env release --body '<subscription id>'
gh variable set AZURE_SIGNING_ENDPOINT --env release --body 'https://<region>.codesigning.azure.net/'
gh variable set AZURE_SIGNING_PROFILE --env release --body '<certificate profile name>'
gh variable set AZURE_SIGNING_ACCOUNT --env release --body '<signing account name>'
```

### 6. Test with a pre-release

Push a hyphenated tag such as `v0.8.1-rc1`. Pre-releases are not offered by the in-app
updater or sent to winget. Then check the published file:

```powershell
gh release download v0.8.1-rc1 --pattern guise.exe
Get-AuthenticodeSignature guise.exe | Format-List Status, SignerCertificate, TimeStamperCertificate
```

`Status` should be `Valid`, with a timestamp certificate present.

## Good to know

- **SmartScreen may still warn at first.** Signing names the publisher, but reputation
  builds with downloads.
- **Identity validation expires.** Microsoft sends reminders from 60 days before. If it
  lapses, certificates stop renewing and releases fail at the Sign step. Files already
  signed stay valid because they are timestamped.
- **Only the exe is signed.** `install.ps1` is run through `irm | iex`, which does not
  check script signatures. The script and the in-app updater still verify the SHA-256
  only, not the publisher.
