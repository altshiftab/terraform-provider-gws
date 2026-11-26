package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestAddressValue(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		returned   string
		configured types.String
		want       types.String
	}{
		{name: "same case", returned: "a@example.com", configured: types.StringValue("a@example.com"), want: types.StringValue("a@example.com")},
		{name: "lowercased by Google", returned: "a.b@example.com", configured: types.StringValue("A.B@Example.com"), want: types.StringValue("A.B@Example.com")},
		{name: "another address", returned: "c@example.com", configured: types.StringValue("A@example.com"), want: types.StringValue("c@example.com")},
		{name: "import", returned: "a@example.com", configured: types.StringNull(), want: types.StringValue("a@example.com")},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			if got := addressValue(testCase.returned, testCase.configured); !got.Equal(testCase.want) {
				t.Errorf("got %v, want %v", got, testCase.want)
			}
		})
	}
}

func TestOptionalValues(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		got  attr.Value
		want attr.Value
	}{
		{name: "string set", got: optionalStringValue("x", types.StringNull()), want: types.StringValue("x")},
		{name: "string configured empty", got: optionalStringValue("", types.StringValue("")), want: types.StringValue("")},
		{name: "string unset", got: optionalStringValue("", types.StringNull()), want: types.StringNull()},
		{name: "string cleared remotely", got: optionalStringValue("", types.StringValue("x")), want: types.StringNull()},
		{name: "bool true", got: optionalBoolValue(true, types.BoolNull()), want: types.BoolValue(true)},
		{name: "bool configured false", got: optionalBoolValue(false, types.BoolValue(false)), want: types.BoolValue(false)},
		{name: "bool unset", got: optionalBoolValue(false, types.BoolNull()), want: types.BoolNull()},
		{name: "int configured 0", got: optionalInt64Value(0, types.Int64Value(0)), want: types.Int64Value(0)},
		{name: "int set", got: optionalInt64Value(5, types.Int64Value(0)), want: types.Int64Value(5)},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			if !testCase.got.Equal(testCase.want) {
				t.Errorf("got %v, want %v", testCase.got, testCase.want)
			}
		})
	}
}
