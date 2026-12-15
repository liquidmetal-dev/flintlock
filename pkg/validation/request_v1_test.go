package validation

import (
	"strings"
	"testing"

	. "github.com/onsi/gomega"

	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/pkg/ptr"
)

func validSnapshotSourceV1() *flintlockv1.SnapshotSource {
	return &flintlockv1.SnapshotSource{
		Snapshot: &flintlockv1.SnapshotRef{Ref: &flintlockv1.SnapshotRef_Uid{Uid: "snap-uid"}},
		Name:     "restored",
	}
}

func TestValidateCreateMicroVMRequestV1(t *testing.T) {
	tt := []struct {
		name    string
		req     *flintlockv1.CreateMicroVMRequest
		wantErr error
	}{
		{
			name:    "nil request",
			req:     nil,
			wantErr: ErrCreateRequestRequired,
		},
		{
			name: "microvm spec",
			req: &flintlockv1.CreateMicroVMRequest{
				Source: &flintlockv1.CreateMicroVMRequest_Microvm{
					Microvm: &flintlockv1.MicroVMSpec{Id: "vm"},
				},
			},
		},
		{
			name: "nil microvm inside oneof",
			req: &flintlockv1.CreateMicroVMRequest{
				Source: &flintlockv1.CreateMicroVMRequest_Microvm{Microvm: nil},
			},
			wantErr: ErrMicroVMOrSnapshotSource,
		},
		{
			name: "nil snapshot source inside oneof",
			req: &flintlockv1.CreateMicroVMRequest{
				Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{SnapshotSource: nil},
			},
			wantErr: ErrMicroVMOrSnapshotSource,
		},
		{
			name: "snapshot source by uid",
			req: &flintlockv1.CreateMicroVMRequest{
				Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{
					SnapshotSource: validSnapshotSourceV1(),
				},
			},
		},
		{
			name: "snapshot source by name",
			req: &flintlockv1.CreateMicroVMRequest{
				Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{
					SnapshotSource: &flintlockv1.SnapshotSource{
						Snapshot: &flintlockv1.SnapshotRef{
							Ref: &flintlockv1.SnapshotRef_Named{
								Named: &flintlockv1.NamedRef{Name: "nightly", Namespace: "ns"},
							},
						},
						Name:       "restored",
						MemoryMode: flintlockv1.MemoryMode_MEMORY_MODE_FILE,
						NetworkOverrides: []*flintlockv1.HostNetworkOverride{
							{GuestDeviceName: "eth1", HostDeviceName: "tap-restored"},
						},
					},
				},
			},
		},
		{
			name:    "neither microvm nor snapshot source",
			req:     &flintlockv1.CreateMicroVMRequest{},
			wantErr: ErrMicroVMOrSnapshotSource,
		},
		{
			name: "snapshot source without name",
			req: &flintlockv1.CreateMicroVMRequest{
				Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{
					SnapshotSource: &flintlockv1.SnapshotSource{
						Snapshot: &flintlockv1.SnapshotRef{Ref: &flintlockv1.SnapshotRef_Uid{Uid: "snap-uid"}},
					},
				},
			},
			wantErr: ErrSnapshotSourceNameRequired,
		},
		{
			name: "snapshot source without snapshot",
			req: &flintlockv1.CreateMicroVMRequest{
				Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{
					SnapshotSource: &flintlockv1.SnapshotSource{Name: "restored"},
				},
			},
			wantErr: ErrSnapshotSourceRefRequired,
		},
		{
			name: "snapshot ref with neither uid nor name",
			req: &flintlockv1.CreateMicroVMRequest{
				Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{
					SnapshotSource: &flintlockv1.SnapshotSource{
						Snapshot: &flintlockv1.SnapshotRef{},
						Name:     "restored",
					},
				},
			},
			wantErr: ErrSnapshotRefInvalid,
		},
		{
			name: "unknown memory mode",
			req: func() *flintlockv1.CreateMicroVMRequest {
				source := validSnapshotSourceV1()
				source.MemoryMode = flintlockv1.MemoryMode(99)

				return &flintlockv1.CreateMicroVMRequest{
					Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{SnapshotSource: source},
				}
			}(),
			wantErr: ErrSnapshotMemoryModeUnknown,
		},
		{
			name: "network override without host device",
			req: func() *flintlockv1.CreateMicroVMRequest {
				source := validSnapshotSourceV1()
				source.NetworkOverrides = []*flintlockv1.HostNetworkOverride{{GuestDeviceName: "eth1"}}

				return &flintlockv1.CreateMicroVMRequest{
					Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{SnapshotSource: source},
				}
			}(),
			wantErr: ErrSnapshotNetworkOverrideName,
		},
		{
			name: "network override with invalid host device name",
			req: func() *flintlockv1.CreateMicroVMRequest {
				source := validSnapshotSourceV1()
				source.NetworkOverrides = []*flintlockv1.HostNetworkOverride{
					{GuestDeviceName: "eth1", HostDeviceName: "this-name-is-way-too-long"},
				}

				return &flintlockv1.CreateMicroVMRequest{
					Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{SnapshotSource: source},
				}
			}(),
			wantErr: ErrSnapshotNetworkOverrideHostName,
		},
		{
			name: "snapshot source with valid uid",
			req: func() *flintlockv1.CreateMicroVMRequest {
				source := validSnapshotSourceV1()
				source.Uid = ptr.String("01ARZ3NDEKTSV4RRFFQ69G5FAV")

				return &flintlockv1.CreateMicroVMRequest{
					Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{SnapshotSource: source},
				}
			}(),
		},
		{
			name: "snapshot source with path traversal uid",
			req: func() *flintlockv1.CreateMicroVMRequest {
				source := validSnapshotSourceV1()
				source.Uid = ptr.String("../escape")

				return &flintlockv1.CreateMicroVMRequest{
					Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{SnapshotSource: source},
				}
			}(),
			wantErr: ErrSnapshotSourceUIDInvalid,
		},
		{
			name: "snapshot source with overlong uid",
			req: func() *flintlockv1.CreateMicroVMRequest {
				source := validSnapshotSourceV1()
				source.Uid = ptr.String(strings.Repeat("a", models.UIDLength+1))

				return &flintlockv1.CreateMicroVMRequest{
					Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{SnapshotSource: source},
				}
			}(),
			wantErr: ErrSnapshotSourceUIDInvalid,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			err := ValidateCreateMicroVMRequestV1(tc.req)
			if tc.wantErr == nil {
				g.Expect(err).NotTo(HaveOccurred())

				return
			}

			g.Expect(err).To(MatchError(tc.wantErr))
		})
	}
}

func TestValidateSnapshotRefV1(t *testing.T) {
	tt := []struct {
		name    string
		ref     *flintlockv1.SnapshotRef
		wantErr error
	}{
		{name: "nil ref", wantErr: ErrSnapshotRefInvalid},
		{name: "empty ref", ref: &flintlockv1.SnapshotRef{}, wantErr: ErrSnapshotRefInvalid},
		{name: "empty uid", ref: &flintlockv1.SnapshotRef{Ref: &flintlockv1.SnapshotRef_Uid{}}, wantErr: ErrSnapshotRefInvalid},
		{name: "valid uid", ref: &flintlockv1.SnapshotRef{Ref: &flintlockv1.SnapshotRef_Uid{Uid: "snap-1"}}},
		{
			name:    "named without namespace",
			ref:     &flintlockv1.SnapshotRef{Ref: &flintlockv1.SnapshotRef_Named{Named: &flintlockv1.NamedRef{Name: "snap"}}},
			wantErr: ErrSnapshotRefInvalid,
		},
		{
			name:    "named without name",
			ref:     &flintlockv1.SnapshotRef{Ref: &flintlockv1.SnapshotRef_Named{Named: &flintlockv1.NamedRef{Namespace: "ns"}}},
			wantErr: ErrSnapshotRefInvalid,
		},
		{
			name: "valid named",
			ref: &flintlockv1.SnapshotRef{
				Ref: &flintlockv1.SnapshotRef_Named{Named: &flintlockv1.NamedRef{Name: "snap", Namespace: "ns"}},
			},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			err := ValidateSnapshotRefV1(tc.ref)
			if tc.wantErr == nil {
				g.Expect(err).NotTo(HaveOccurred())

				return
			}

			g.Expect(err).To(MatchError(tc.wantErr))
		})
	}
}

func TestValidateCreateSnapshotRequestV1(t *testing.T) {
	tt := []struct {
		name    string
		req     *flintlockv1.CreateSnapshotRequest
		wantErr error
	}{
		{name: "nil request", wantErr: ErrCreateSnapshotRequired},
		{name: "missing source uid", req: &flintlockv1.CreateSnapshotRequest{}, wantErr: ErrSnapshotSourceUIDRequired},
		{name: "valid minimal", req: &flintlockv1.CreateSnapshotRequest{SourceUid: "vm-1"}},
		{
			name:    "explicit empty name",
			req:     &flintlockv1.CreateSnapshotRequest{SourceUid: "vm-1", Name: ptr.String("")},
			wantErr: ErrSnapshotNameEmpty,
		},
		{
			name: "valid with name and stop",
			req: &flintlockv1.CreateSnapshotRequest{
				SourceUid: "vm-1",
				Name:      ptr.String("nightly"),
				After:     flintlockv1.SnapshotAfter_SNAPSHOT_AFTER_STOP,
			},
		},
		{
			name:    "unknown after value",
			req:     &flintlockv1.CreateSnapshotRequest{SourceUid: "vm-1", After: flintlockv1.SnapshotAfter(99)},
			wantErr: ErrSnapshotAfterUnknown,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			err := ValidateCreateSnapshotRequestV1(tc.req)
			if tc.wantErr == nil {
				g.Expect(err).NotTo(HaveOccurred())

				return
			}

			g.Expect(err).To(MatchError(tc.wantErr))
		})
	}
}
