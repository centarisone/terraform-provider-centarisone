package provider

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

type stringCheck struct {
	description string
	valid       func(string) bool
}

func (v stringCheck) Description(context.Context) string { return v.description }

func (v stringCheck) MarkdownDescription(context.Context) string { return v.description }

func (v stringCheck) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !v.valid(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid CentarisOne attribute", v.description)
	}
}

func oneOf(values ...string) []validator.String {
	return []validator.String{stringCheck{
		description: "Expected one of: " + strings.Join(values, ", ") + ".",
		valid:       func(value string) bool { return slices.Contains(values, value) },
	}}
}

var nameValidator = []validator.String{stringCheck{
	description: "Use a nonempty name with no leading or trailing whitespace.",
	valid:       func(value string) bool { return value != "" && value == strings.TrimSpace(value) },
}}

var (
	resourceNumber = regexp.MustCompile(`^[0-9]{16}$`)
	slugPattern    = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	uuidPattern    = regexp.MustCompile(`^([0-9a-f]{32}|[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12})$`)
)

// CentarisOne creates an application with a UUID as its slug, but its paths refuse that slug.
func isSlug(value string) bool {
	return len(value) <= 100 && slugPattern.MatchString(value) && !uuidPattern.MatchString(value)
}

var numberValidator = []validator.String{stringCheck{
	description: "Use the 16-digit number that CentarisOne gave the resource.",
	valid:       resourceNumber.MatchString,
}}

var slugValidator = []validator.String{stringCheck{
	description: "Use only lowercase letters, digits and -, at most 100 characters, and not a UUID.",
	valid:       isSlug,
}}
