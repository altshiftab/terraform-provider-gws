package provider

import (
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Terraform checks what an apply leaves in state against what the plan said it would, and a
// resource whose create ends anywhere else is tainted: destroyed and created again on the next
// apply. The helpers here read what Google answers back as the configuration said it, wherever
// the two say the same thing.

// addressValue is returned, an address as Google answers with it, kept in the configured spelling
// where the two differ only in case: Google lowercases the addresses it stores.
func addressValue(returned string, configured types.String) types.String {
	if !configured.IsNull() && !configured.IsUnknown() && strings.EqualFold(returned, configured.ValueString()) {
		return configured
	}

	return types.StringValue(returned)
}

// optionalStringValue is returned for an optional attribute Google answers with an empty string for
// both "unset" and "set to nothing": empty, it stays as configured, null or "".
func optionalStringValue(returned string, configured types.String) types.String {
	if returned != "" {
		return types.StringValue(returned)
	}
	if !configured.IsNull() && !configured.IsUnknown() && configured.ValueString() == "" {
		return configured
	}

	return types.StringNull()
}

// optionalBoolValue is returned for an optional attribute Google leaves out when it is false: false,
// it stays as configured, null or false.
func optionalBoolValue(returned bool, configured types.Bool) types.Bool {
	if returned {
		return types.BoolValue(true)
	}
	if !configured.IsNull() && !configured.IsUnknown() && !configured.ValueBool() {
		return configured
	}

	return types.BoolNull()
}

// optionalInt64Value is returned for an optional attribute Google leaves out when it is 0: 0, it
// stays as configured, null or 0.
func optionalInt64Value(returned int64, configured types.Int64) types.Int64 {
	if returned != 0 {
		return types.Int64Value(returned)
	}
	if !configured.IsNull() && !configured.IsUnknown() && configured.ValueInt64() == 0 {
		return configured
	}

	return types.Int64Null()
}

// isCleared reports whether a configured string asks for the value to be emptied: null or "".
func isCleared(configured types.String) bool {
	return !configured.IsUnknown() && configured.ValueString() == ""
}
