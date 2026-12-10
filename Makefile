# OpenAPI code generation for the Terraform provider.
# codegen-local reads the sibling hub checkout.
# codegen downloads the hub from GitHub and fails until that repository is pushed.
# Generated files stay in internal/generated/. Existing resources are not overwritten.

OPENAPI_GEN_VERSION ?= v0.3.0
FRAMEWORK_GEN_VERSION ?= v0.4.1
TFPLUGINGEN_OPENAPI ?= go run github.com/hashicorp/terraform-plugin-codegen-openapi/cmd/tfplugingen-openapi@$(OPENAPI_GEN_VERSION)
TFPLUGINGEN_FRAMEWORK ?= go run github.com/hashicorp/terraform-plugin-codegen-framework/cmd/tfplugingen-framework@$(FRAMEWORK_GEN_VERSION)

REMOTE_SPEC ?= https://raw.githubusercontent.com/centarisone/openapi/main/openapi.yaml
LOCAL_SPEC ?= ../openapi/openapi.yaml
DOWNLOADED_SPEC ?= .codegen/openapi.yaml
SPEC_OUT ?= internal/generated/provider-code-spec.json

.PHONY: codegen codegen-local

codegen:
	@mkdir -p internal/generated $(dir $(DOWNLOADED_SPEC))
	curl --fail --silent --show-error --location "$(REMOTE_SPEC)" --output "$(DOWNLOADED_SPEC).tmp" || { rm -f "$(DOWNLOADED_SPEC).tmp"; exit 1; }
	@mv "$(DOWNLOADED_SPEC).tmp" "$(DOWNLOADED_SPEC)"
	$(TFPLUGINGEN_OPENAPI) generate --config generator_config.yml --output "$(SPEC_OUT)" "$(DOWNLOADED_SPEC)"
	$(TFPLUGINGEN_FRAMEWORK) generate data-sources --input "$(SPEC_OUT)" --output internal/generated

codegen-local:
	@mkdir -p internal/generated
	$(TFPLUGINGEN_OPENAPI) generate --config generator_config.yml --output "$(SPEC_OUT)" "$(LOCAL_SPEC)"
	$(TFPLUGINGEN_FRAMEWORK) generate data-sources --input "$(SPEC_OUT)" --output internal/generated
