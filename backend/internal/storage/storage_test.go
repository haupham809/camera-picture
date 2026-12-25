package storage

import (
	"context"
	"testing"
)

type stub struct{ id ProviderID }

func (s stub) ID() ProviderID             { return s.id }
func (s stub) Capabilities() []Capability { return nil }
func (s stub) Upload(context.Context, string, UploadSpec) (Target, error) {
	return Target{}, nil
}
func (s stub) Confirm(context.Context, string, string, string) (int64, error) { return 0, nil }
func (s stub) Download(context.Context, string, string) (Target, error)       { return Target{}, nil }
func (s stub) Delete(context.Context, string, string) error                   { return nil }
func (s stub) Usage(context.Context, string) (Usage, error)                   { return Usage{}, nil }

// TestOptionsOrderIsStable chạy nhiều lần vì thứ tự duyệt map của Go là ngẫu nhiên: một
// lần chạy xanh không chứng minh được gì.
func TestOptionsOrderIsStable(t *testing.T) {
	want := []ProviderID{ProviderDevice, ProviderManaged, ProviderGoogleDrive, ProviderICloud}
	for i := 0; i < 50; i++ {
		got := NewRegistry(stub{ProviderICloud}, stub{ProviderGoogleDrive}, stub{ProviderManaged}).Options()
		if len(got) != len(want) {
			t.Fatalf("có %d lựa chọn, muốn %d", len(got), len(want))
		}
		for j := range want {
			if got[j].Provider != want[j] {
				t.Fatalf("vị trí %d là %q, muốn %q", j, got[j].Provider, want[j])
			}
		}
	}
}
