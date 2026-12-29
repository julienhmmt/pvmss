package httpapi

import "pvmss/server/internal/policy"

// gabaritFields is the JSON form of a policy.Gabarit: with T = int the values
// themselves, with T = *int a patch where a missing field is nil. Its fields
// mirror policy.Gabarit, so gabaritFields[int] converts to and from it.
type gabaritFields[T any] struct {
	MaxSockets       T `json:"maxSockets"`
	MaxCores         T `json:"maxCores"`
	MaxMemoryMB      T `json:"maxMemoryMB"`
	MaxDiskPerVMGB   T `json:"maxDiskPerVmGb"`
	MaxDisksPerVM    T `json:"maxDisksPerVm"`
	MaxNetworkCards  T `json:"maxNetworkCards"`
	MaxSnapshots     T `json:"maxSnapshots"`
	IsolationVLANTag T `json:"isolationVlanTag"`
	VMIDMin          T `json:"vmidMin"`
	VMIDMax          T `json:"vmidMax"`
	LeaseDays        T `json:"leaseDays"`
	LeaseWarningDays T `json:"leaseWarningDays"`
	LeaseGraceDays   T `json:"leaseGraceDays"`
}

// gabaritFieldNames are the JSON names of gabaritFields, in the order of values.
var gabaritFieldNames = []string{
	"maxSockets", "maxCores", "maxMemoryMB", "maxDiskPerVmGb", "maxDisksPerVm", "maxNetworkCards",
	"maxSnapshots", "isolationVlanTag", "vmidMin", "vmidMax", "leaseDays",
	"leaseWarningDays", "leaseGraceDays",
}

func (f *gabaritFields[T]) values() []*T {
	return []*T{
		&f.MaxSockets, &f.MaxCores, &f.MaxMemoryMB, &f.MaxDiskPerVMGB, &f.MaxDisksPerVM, &f.MaxNetworkCards,
		&f.MaxSnapshots, &f.IsolationVLANTag, &f.VMIDMin, &f.VMIDMax, &f.LeaseDays,
		&f.LeaseWarningDays, &f.LeaseGraceDays,
	}
}

func applyGabaritPatch(gabarit *policy.Gabarit, patch *gabaritFields[*int]) {
	if patch == nil {
		return
	}

	fields := gabaritFields[int](*gabarit)
	values := fields.values()

	for i, value := range patch.values() {
		if *value != nil {
			*values[i] = **value
		}
	}

	*gabarit = policy.Gabarit(fields)
}
