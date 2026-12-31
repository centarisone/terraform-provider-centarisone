# CentarisOne Terraform provider

This provider manages the CentarisOne resources needed for an internal product bootstrap. It uses OAuth client credentials. CentarisOne enforces the permissions of the configured service account.

```hcl
terraform {
  required_providers {
    centarisone = {
      source = "centarisone/centarisone"
    }
  }
}
```

## Which CentarisOne it needs

Every resource needs a CentarisOne release after 0.2.0, because CentarisOne 0.2.0 names projects and applications by UUID in its API.

| Resource | Also needs | Tried with |
| --- | --- | --- |
| `centarisone_project` | The field `email_password_enabled`, for every use of the resource, because each create and update sends it | A local CentarisOne, built from its next version, before it had this field. The field with a fake server only |
| `centarisone_project_identity_provider`, `centarisone_group` | The rule that lets an `operator` service account write them | A fake server only |
| `centarisone_permission`, `centarisone_role`, `centarisone_policy`, `centarisone_project_mail_server`, `centarisone_project_platform_mail`, and the sender of `centarisone_oidc_application` | | A fake server only |
| All others | | A local CentarisOne, built from its next version |

## Local development

Run the following from the repository root with Go 1.27.5 or later:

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
  # issuer = "http://127.0.0.1:20010"
}
```

Set `CENTARISONE_ISSUER`, `CENTARISONE_CLIENT_ID`, and `CENTARISONE_CLIENT_SECRET` of a service account. Pass secrets from the environment or from ephemeral Terraform values. Use a disposable instance for integration tests. The issuer must use HTTPS, except for a loopback development instance. `http://127.0.0.1:20010` is a core on this machine.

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

## Google client of a project

```hcl
resource "centarisone_project_identity_provider" "google" {
  project_number        = centarisone_project.shop.project_number
  identity_provider     = "google"
  client_id             = var.google_client_id
  client_secret_wo      = var.google_client_secret
  client_secret_version = 1
}
```

This needs a CentarisOne release after 0.2.0. Only an `operator` service account can manage it. The built-in project has no client of its own, and the client of the server is not a resource: an owner of Platform sets it in Business.

The consent page of Google then shows the name of the project. Only an identity provider with the brand `google` takes a client of a project. In the Google console, the client needs the redirect address `<issuer>/login/callback`. For a project with a sign-in domain that is `https://<domain>/login/callback`.

Terraform does not keep the secret in the plan or the state, so it cannot see that somebody changed it. To send the secret again, increment `client_secret_version`. Another `client_id` always needs its secret, so the plan is refused when the version stays the same.

When the project already has a client, the create is refused. Import that client; the first apply then sends the secret of your configuration. Removing the resource gives the project the client of the server back.

Another `project_number` or `identity_provider` removes the old client before it sets the new one. If CentarisOne then refuses the new one, the old project uses the client of the server.

## Password at email sign-in

```hcl
resource "centarisone_project" "shop" {
  slug                   = "shop"
  name                   = "Shop"
  email_password_enabled = false
}
```

`email_password_enabled` says whether email sign-in offers a password in the project. The default is `true`. Email sign-in offers a password only when the `email` provider and the project both allow it. The built-in project always has `true`.

With `false`:

- A code or link still signs in.
- A password that exists stays and works in other projects.
- **A project without a mail server that can send a code offers no email sign-in at all.** Before you set `false`, apply `platform_mail`, or a server whose `status` is `current`, in a run of its own, as below.

A change that somebody made outside Terraform shows up in the next plan.

A CentarisOne that does not have this field is too old: the provider says so and changes nothing. Update CentarisOne first.

A project from an earlier version of the provider gets the value of CentarisOne at the next refresh. When somebody turned the password off and the configuration does not say so, the plan shows the change back to `true`. Write `email_password_enabled = false` to keep it off.

## Mail of a project

A project can have a mail server of its own, and it can be allowed to send through the server of Platform. **A project with its own server needs `platform_mail` too:** mail to set a password, add an address, connect an account or change the second factor goes only through Platform or the environment. Without `platform_mail`, the sign-in pages do not offer these things. My Account can always send these mails, also without `platform_mail`.

```hcl
resource "centarisone_project_mail_server" "shop" {
  project_number   = centarisone_project.shop.project_number
  host             = "smtp.mail.example"
  port             = 465
  tls              = "implicit"
  username         = "shop"
  password_wo      = var.shop_mail_password
  password_version = 1
  sender_name      = "Shop"
  sender_address   = "login@shop.example"
}

resource "centarisone_project_platform_mail" "blog" {
  project_number      = centarisone_project.blog.project_number
  platform_mail       = true
  platform_mail_limit = 1000
}
```

Both need a CentarisOne release after 0.2.0. Only an `operator` service account that may manage projects can manage them, and not for the built-in project.

**An apply does not put a mail server to use.** It saves the server, and `status` is then `pending`. An operator opens the project in Business, sends a test mail and types its code. Only then `status` becomes `current`. Until then the project sends as before, so a new project without `platform_mail` sends no sign-in mail, except through the server of the organization of a person.

- **Every change waits again.** After a change of any field or of the password, the new values are pending and the server in use stays the old one. The state shows the pending values.
- **Port and tls.** Port 465 needs `implicit`. Ports 587 and 2525 need `starttls`. The host must lead to a public address.
- **Password.** Terraform does not keep it in the plan or the state, so it cannot see that somebody changed it. To send it again, increment `password_version`. Another `host`, `port`, `tls` or `username` always needs the password, so the plan is refused when the version stays the same.
- **A server that exists.** The create is refused. Import that server; the first apply then sends your configuration and its password.
- **Removing the resource** removes the server in use and the pending one. The project then sends through Platform when `platform_mail` allows it, and else sends no sign-in mail, except through the server of the organization of a person.

`platform_mail` lets a project send through the server of Platform, or of the environment. Sign-in mail goes that way only when neither the project nor the organization of the person has a server. `platform_mail_limit` is the most mails in a calendar month in UTC; leave it out for no limit. Every project has this setting, so a create takes over the present one. Removing the resource sets it to `false` without a limit, as for a new project.

An application can have its own `email_sender_name` and `email_sender_address`:

- The name takes the place of the name of the server that sends. At the server of an organization, the name counts only together with an `email_sender_address` on the domain of that server.
- CentarisOne accepts the address only on a domain that the server allows (`MAIL_SENDER_DOMAINS`), also when the project has its own mail server. It counts only on the domain of the server that sends. To send from the domain of a product, set `sender_address` on the mail server instead.
- Leave them out for the values of the server. A value that somebody set in Business and that is not in your configuration shows up as a change in the next plan, so add it before you apply.

## Permissions and roles of a project

```hcl
resource "centarisone_permission" "shop" {
  for_each = {
    "product.read"  = "See the products"
    "product.write" = "Change the products"
  }

  project_number = centarisone_project.shop.project_number
  key            = each.key
  description    = each.value

  lifecycle {
    create_before_destroy = true
  }
}

resource "centarisone_role" "cashier" {
  project_number = centarisone_project.shop.project_number
  key            = "cashier"
  name           = "Cashier"
  permissions    = [centarisone_permission.shop["product.read"].key]
}
```

This needs a CentarisOne release after 0.2.0. An `operator` service account manages every project except the built-in one. An `infra_as_code` service account manages its own project. A `backend` one only reads roles.

**Permission.** CentarisOne refuses to delete a permission that a role or a policy still has. Keep `create_before_destroy = true` on every permission: without it Terraform deletes the permission before it changes the role, and the apply fails each time. The key of a deleted permission is free again.

**Role.** `permissions` is the complete list, and `["*"]` gives every permission of the project. Leave it out for a role without permissions. A role that belongs to one organization is not managed here.

The key of a role is never free again, also after a delete. Another `key` therefore deletes the role and makes a new one, and do not use `-replace` or `taint` on a role. A deleted role stops for everybody who has it, at the latest when their access token ends:

- People do not get the new role. Give it to them in Business.
- Groups lose it. A `centarisone_group` that refers to the role gets the new one in the same run.
- An application that adds people with this role at their first sign-in adds nobody until its setting names another role.

## Policies of a project

```hcl
resource "centarisone_policy" "own_outlet" {
  project_number = centarisone_project.shop.project_number
  key            = "own-outlet"
  name           = "Only the own outlet"
  effect         = "deny"
  permissions    = [centarisone_permission.shop["product.write"].key]
  condition      = "!(resource.attributes.outlet_id in subject.attributes.outlet_ids)"

  lifecycle {
    create_before_destroy = true
  }
}
```

**A policy is never in the access token.** Only the check API of CentarisOne uses it. A product that reads `permissions` from the token does not see a policy: it still finds a permission that a `deny` takes away. Use a policy only when the product asks the check API.

This needs a CentarisOne release after 0.2.0. The same service accounts as for a role can manage it.

- **Effect.** A `deny` wins over every role and every `allow`.
- **Condition.** It is a CEL expression over `subject`, `organization`, `resource`, `context` and `now`. CentarisOne checks it when it saves the policy, so a wrong expression fails in the apply and not in the plan. Nothing changes then. When an expression fails during a check, an `allow` does not count and a `deny` does.
- **Permissions.** At least one, or `["*"]` for every permission of the project.
- **Key.** It is never free again, also after a delete, so do not use `-replace` or `taint` on a policy. Keep `create_before_destroy = true`: with another `key`, a `deny` then works without a gap.

A policy of one organization is not managed here, and only such a policy can read groups.

## Groups of an organization

```hcl
resource "centarisone_group" "cashiers" {
  organization_number = var.shop_organization_number
  key                 = "cashiers"
  name                = "Cashiers"

  roles = [{
    project_number = centarisone_role.cashier.project_number
    role_key       = centarisone_role.cashier.key
  }]

  lifecycle {
    prevent_destroy = true
  }
}
```

This needs a CentarisOne release after 0.2.0 that lets an `operator` service account manage groups. No other kind can do it. The groups of the organization Platform and the roles of the built-in project are not managed here.

An `operator` service account cannot change the roles of a group, or delete it, while a person in it holds the role `owner`. The apply then fails with 403, and nothing changes. Manage such a group in Business.

People are added and removed in Business. Terraform does not read them, and the state never holds them.

The key of a group is never free again, also after a delete. Another `key` or `organization_number` makes a new group with nobody in it, and everybody in the old one loses its roles. Keep `prevent_destroy = true` to stop that. CentarisOne also refuses to delete a group that a policy lists.

`roles` is the complete list, so a role that somebody added in Business shows up as a change in the next plan. The organization must use the project of each role. When the organization has its own role with the same key, the group gets that one. A condition on a role cannot be written here: Terraform warns about it and refuses a plan that changes the roles or the key of that group, because the change would remove the condition. Terraform sees this only when the role and the group are in the same plan. Before you change the key of a role in another state or with `-target`, look for a condition in the groups that have it.

## Resources

Resources are known by the public identifiers of CentarisOne: a 16-digit number for projects and organizations, a slug for applications and identity providers, and a key for permissions, roles, policies and groups. The provider doesn't take UUIDs.

```hcl
data "centarisone_organization" "operator" {
  slug = "platform"
}

resource "centarisone_project" "shop" {
  slug = "shop"
  name = "Shop"
}

resource "centarisone_oidc_application" "shop_api" {
  project_number        = centarisone_project.shop.project_number
  slug                  = "shop-api"
  name                  = "Shop API"
  client_type           = "confidential"
  redirect_uris         = ["https://shop.example/callback"]
  identity_providers    = ["google"]
  client_secret_wo      = var.shop_api_client_secret
  client_secret_version = 1
}

resource "centarisone_application_service_account" "shop_api" {
  project_number   = centarisone_project.shop.project_number
  application_slug = centarisone_oidc_application.shop_api.slug
}

resource "centarisone_organization_subscription" "operator" {
  organization_number = data.centarisone_organization.operator.organization_number
  project_number      = centarisone_project.shop.project_number
}
```

A slug is never free again, also after its project or application is deleted, so changing one in Terraform deletes the resource and makes another. Another `project_number` or `client_type` also needs a new application: change its `slug` in the same run, or the plan is refused. Do not use `-replace` or `taint` on a project or an application. Terraform would delete it and could not make it again. An organization slug is unique on the whole server.

`backchannel_logout_uri` is the address of an application that CentarisOne calls when a session ends. Leave it out to have none. A value that somebody set in Business and that is not in your configuration shows up as a change in the next plan, so add it before you apply.

| Resource | Import ID |
| --- | --- |
| `centarisone_project`, `centarisone_project_domain`, `centarisone_project_mail_server`, `centarisone_project_platform_mail` | `project_number` |
| `centarisone_oidc_application` | `project_number:slug` |
| `centarisone_application_service_account` | `project_number:application_slug` |
| `centarisone_project_identity_provider` | `project_number:identity_provider` |
| `centarisone_permission`, `centarisone_role`, `centarisone_policy` | `project_number:key` |
| `centarisone_group` | `organization_number:key` |
| `centarisone_organization_subscription` | `organization_number:project_number` |

## Errors and lost answers

An error shows the code, the message, the fields and the request ID of CentarisOne. Secrets and tokens are cut out of it.

The provider tries a request three times at most when the connection is lost, or when CentarisOne is busy or limits the rate. A write carries the same `Idempotency-Key` on each try, so CentarisOne answers a repeated one with the first result. After an error of its own CentarisOne can run the write again, with the same values.

When the create of a project, an application, a role, a permission, a policy, a group, a mail server or a Google client of a project still has no answer, the error says how to import it if it exists. Apply the other resources again.

## Built-in resources

CentarisOne makes the project and the organization Platform itself, with the applications in that project. Do not import that project or its applications: CentarisOne refuses changes to them. Read the organization through the data source, as above.

## Operator organization subscriptions

CentarisOne authorizes an operator service account to add a product subscription. Removing a subscription while its project still exists requires a principal that the server permits to remove it. An operator service account can therefore encounter a permission error when Terraform tries to remove an individual subscription. Coordinate that removal with the instance operator before planning a teardown that contains the subscription resource.

Use one locked bootstrap state and run only one writer for the operator organization's subscriptions. Do not edit those subscriptions through another Terraform state, the API, or the console while an apply is running. The API currently replaces the full list, so a separate writer could overwrite a concurrent change. Supporting concurrent writers requires an atomic subscription endpoint or conditional updates in CentarisOne.

## Release

release-please opens a release pull request on `main`.

1. Read the release pull request.
2. Merge the release pull request. release-please then makes the tag `v<version>` and a draft release.
3. Wait until the job `build` of the workflow `.github/workflows/publish.yml` passes.
4. Approve the deployment to the environment `release` within 30 days.

The job `publish` then signs the checksums, adds the files to the draft release and publishes it. Do not publish the draft by hand. Nobody can move or delete a tag.

If the workflow `release` fails, run it again before you run `publish` again. If the version then has two drafts, delete the empty one.

If the workflow `publish` fails:

- If the cause is temporary, run the failed jobs again within 30 days. Then approve the deployment again.
- If the GPG key or its passphrase is wrong, correct the secret in the environment `release`. Then run the failed jobs again.
- If the code or the workflow has an error, merge a `fix` commit into `main`. Then release the next version and delete the draft of the failed one.
