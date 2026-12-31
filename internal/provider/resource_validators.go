package provider

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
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
	keyPattern     = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)
	rolePattern    = regexp.MustCompile(`^[a-z0-9]+([-_][a-z0-9]+)*$`)
	uuidPattern    = regexp.MustCompile(`^([0-9a-f]{32}|[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12})$`)
)

// The paths of CentarisOne refuse a UUID.
func isName(value string, pattern *regexp.Regexp) bool {
	return len(value) <= 100 && pattern.MatchString(value) && !uuidPattern.MatchString(value)
}

func isSlug(value string) bool { return isName(value, slugPattern) }

func isPermissionKey(value string) bool { return isName(value, keyPattern) }

func isRoleKey(value string) bool { return isName(value, rolePattern) }

var numberValidator = []validator.String{stringCheck{
	description: "Use the 16-digit number that CentarisOne gave the resource.",
	valid:       resourceNumber.MatchString,
}}

var slugValidator = []validator.String{stringCheck{
	description: "Use only lowercase letters, digits and -, at most 100 characters, and not a UUID.",
	valid:       isSlug,
}}

const permissionKeyRule = "Use words of lowercase letters, digits and _ that start with a letter, joined by dots, such as product.read. At most 100 characters, and not a UUID."

var permissionKeyValidator = []validator.String{stringCheck{description: permissionKeyRule, valid: isPermissionKey}}

var grantValidator = stringCheck{
	description: permissionKeyRule + " Or use * for every permission of the project.",
	valid:       func(value string) bool { return value == "*" || isPermissionKey(value) },
}

var roleKeyValidator = []validator.String{stringCheck{
	description: "Use only lowercase letters, digits, and single - or _ between them, at most 100 characters, and not a UUID.",
	valid:       isRoleKey,
}}

var descriptionValidator = []validator.String{stringCheck{
	description: "Use at most 500 characters, with no leading or trailing whitespace.",
	valid: func(value string) bool {
		return value == strings.TrimSpace(value) && utf8.RuneCountInString(value) <= 500
	},
}}

var conditionValidator = []validator.String{stringCheck{
	description: "Use a CEL expression of at most 2000 characters.",
	valid: func(value string) bool {
		return strings.TrimSpace(value) != "" && utf8.RuneCountInString(value) <= 2000
	},
}}

type eachString struct {
	stringCheck
	required bool
}

func (v eachString) ValidateSet(ctx context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if v.required && len(req.ConfigValue.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid CentarisOne attribute", "Use at least one value.")
	}
	for _, element := range req.ConfigValue.Elements() {
		value, ok := element.(types.String)
		if !ok {
			continue
		}
		if value.IsNull() {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid CentarisOne attribute", "A value cannot be null.")
			continue
		}
		var checked validator.StringResponse
		v.ValidateString(ctx, validator.StringRequest{Path: req.Path.AtSetValue(element), ConfigValue: value}, &checked)
		resp.Diagnostics.Append(checked.Diagnostics...)
	}
}
