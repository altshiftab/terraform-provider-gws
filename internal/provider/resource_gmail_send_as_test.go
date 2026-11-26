package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// testPrivateState is the private state a resource keeps between calls, as a map.
type testPrivateState map[string][]byte

func (p testPrivateState) GetKey(_ context.Context, key string) ([]byte, diag.Diagnostics) {
	return p[key], nil
}

func (p testPrivateState) SetKey(_ context.Context, key string, value []byte) diag.Diagnostics {
	if len(value) == 0 {
		delete(p, key)
	} else {
		p[key] = value
	}
	return nil
}

func TestSignatureThroughSanitising(t *testing.T) {
	t.Parallel()

	configured := types.StringValue("Erin<br/>Ops")
	private := testPrivateState{}

	// The apply: Gmail answers with the signature as its sanitiser rewrote it.
	applied := &gmailSendAsResourceModel{Signature: types.StringValue("Erin<br>Ops")}
	if diagnostics := keepConfiguredSignature(t.Context(), configured, applied, private); diagnostics.HasError() {
		t.Fatalf("keep: %v", diagnostics)
	}
	if !applied.Signature.Equal(configured) {
		t.Fatalf("applied signature %v, want the configured one", applied.Signature)
	}

	testCases := []struct {
		name   string
		stored string
		want   string
	}{
		{name: "as Gmail stored it", stored: "Erin<br>Ops", want: "Erin<br/>Ops"},
		{name: "changed out of band", stored: "Someone else", want: "Someone else"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			previous := testPrivateState{signatureKey: private[signatureKey]}
			next := testPrivateState{signatureKey: private[signatureKey]}
			read := &gmailSendAsResourceModel{Signature: types.StringValue(testCase.stored)}
			if diagnostics := readSignature(t.Context(), read, previous, next); diagnostics.HasError() {
				t.Fatalf("read: %v", diagnostics)
			}
			if read.Signature.ValueString() != testCase.want {
				t.Errorf("read signature %q, want %q", read.Signature.ValueString(), testCase.want)
			}
		})
	}
}
