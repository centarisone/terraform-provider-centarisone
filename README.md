# CentarisOne Terraform provider

This provider manages the CentarisOne resources needed for an internal product bootstrap. It uses OAuth client credentials. CentarisOne enforces the permissions of the configured service account.

Go module: `github.com/centarisone/terraform-provider-centarisone`. Terraform source address: `centarisone/centarisone`. GitHub is empty until `gas push provider`, so local use goes through `dev_overrides`.

`go.mod` has a temporary `replace` of `github.com/centarisone/centarisone-go` to `../centarisone-go`. Remove that `replace` before `gas push provider`, after `gas push go sdk`.

## Local development

Run the following from the repository root with Go 1.27.4 or later:

```sh
go test ./...
go vet ./...
mkdir -p .dev
go build -o .dev/terraform-provider-centarisone .

cat > .dev/terraform.rc <<EOF
provider_installation {
  dev_overrides {
    "centarisone/centarisone" = "$(pwd -P)/.dev"
  }
  direct {}
}
EOF

export TF_CLI_CONFIG_FILE="$(pwd -P)/.dev/terraform.rc"
```

Both files stay in the ignored `.dev/` directory at the repository root. The override lets Terraform commands such as `providers schema -json` load the local plugin directly. Run them from a directory that declares the provider:

```hcl
terraform {
  required_version = ">= 1.11"

  required_providers {
    centarisone = {
      source = "centarisone/centarisone"
    }
  }
}

provider "centarisone" {
  # Existing /api/v1 resources use the OIDC service account.
  # The local core issuer listens on this port. GetSession is not served there.
  # issuer = "http://127.0.0.1:20010"

  # The public API uses an API key. endpoint defaults to https://api.centarisone.com.
  # api_key  = "sk_test_example"
  # endpoint = "https://api.centarisone.com"
}
```

Set `CENTARISONE_ISSUER`, `CENTARISONE_CLIENT_ID`, and `CENTARISONE_CLIENT_SECRET` for existing resources. Set `CENTARIS_API_KEY` for the public API, and optionally `CENTARIS_ENDPOINT` (default `https://api.centarisone.com`). Pass secrets from the environment or from ephemeral Terraform values. Use a disposable instance for integration tests. The issuer must use HTTPS, except for a loopback development instance. `http://127.0.0.1:20010` is that local core port for `/api/v1`.

Generate provider code from the OpenAPI hub into `internal/generated/` only. This does not replace the hand-written resources.

```sh
make codegen-local
```

`make codegen-local` reads `../openapi/openapi.yaml`. `make codegen` downloads `https://raw.githubusercontent.com/centarisone/openapi/main/openapi.yaml`. That download fails until the OpenAPI repository is pushed. A failed download is not committed.

## Sign-in domain of a project

```hcl
resource "centarisone_project_domain" "shop" {
  project_number        = "1234567890123456"
  host                  = "accounts.shop.example"
  confirm_issuer_change = true
}
```

Only an `operator` service account can manage it. The core must run with `CUSTOM_DOMAINS_ENABLED=true`, and DNS, the certificate and the proxy of the host must work first.

Setting, replacing or removing the domain changes the issuer of every application of the project. People who are signed in sign in again. For a project with applications, CentarisOne refuses this without `confirm_issuer_change = true`. Removing uses the value of the last apply, so apply `true` in a run of its own before you remove or replace the domain. Replacing removes the old domain first: when CentarisOne refuses the new host, because another project or CentarisOne itself uses it, the project is on the main issuer until a corrected apply. Import a domain by its project number.

## Operator organization subscriptions

CentarisOne authorizes an operator service account to add a product subscription. Removing a subscription while its project still exists requires a principal that the server permits to remove it. An operator service account can therefore encounter a permission error when Terraform tries to remove an individual subscription. Coordinate that removal with the instance operator before planning a teardown that contains the subscription resource.

Use one locked bootstrap state and run only one writer for the operator organization's subscriptions. Do not edit those subscriptions through another Terraform state, the API, or the console while an apply is running. The API currently replaces the full list, so a separate writer could overwrite a concurrent change. Supporting concurrent writers requires an atomic subscription endpoint or conditional updates in CentarisOne.
