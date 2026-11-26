package provider

import (
	"testing"

	"github.com/altshiftab/utils_go/pkg/cloud/gws/gmail/types/filter"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Gmail leaves out of a filter every criterion that is false, 0 or empty; one configured as such
// has to read back as configured, or the create is inconsistent and the filter tainted.
func TestMapFilterToModel_ZeroValues(t *testing.T) {
	t.Parallel()

	configured := &gmailFilterCriteriaModel{
		From:          types.StringValue("x@example.com"),
		HasAttachment: types.BoolValue(false),
		ExcludeChats:  types.BoolNull(),
		Size:          types.Int64Value(0),
	}
	criteria := mapCriteriaToModel(&filter.Criteria{From: "x@example.com"}, configured)
	if criteria == nil {
		t.Fatal("criteria read back as none")
	}
	if !criteria.HasAttachment.Equal(types.BoolValue(false)) || !criteria.ExcludeChats.IsNull() || !criteria.Size.Equal(types.Int64Value(0)) {
		t.Errorf("criteria read back as %+v", criteria)
	}
	unconfigured := mapCriteriaToModel(&filter.Criteria{From: "x@example.com"}, nil)
	if unconfigured == nil {
		t.Fatal("a data source's criteria read back as none")
	}
	if !unconfigured.HasAttachment.IsNull() {
		t.Errorf("a data source's has_attachment = %v, want null", unconfigured.HasAttachment)
	}

	emptyLabels := types.ListValueMust(types.StringType, nil)
	action, diagnostics := mapActionToModel(t.Context(), &filter.Action{Forward: "y@example.com"}, &gmailFilterActionModel{AddLabelIds: emptyLabels, RemoveLabelIds: types.ListNull(types.StringType)})
	if diagnostics.HasError() || action == nil {
		t.Fatalf("map action: %v, %v", action, diagnostics)
	}
	if !action.AddLabelIds.Equal(emptyLabels) || !action.RemoveLabelIds.IsNull() {
		t.Errorf("labels read back as %v and %v", action.AddLabelIds, action.RemoveLabelIds)
	}
}
