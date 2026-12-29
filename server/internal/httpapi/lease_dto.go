package httpapi

import (
	"pvmss/server/internal/vm"
	"time"
)

// leaseDTO is a VM's lease as every page reads it. Times are RFC3339 UTC.
type leaseDTO struct {
	ExpiresAt string `json:"expiresAt"`
	// Stage is active, soon, last_day, expired or grace (vm.LeaseStage).
	Stage string `json:"stage"`
	// Since is when the stage began; absent for active.
	Since string `json:"since,omitempty"`
	// DeletesAt is when the VM is deleted; set only in the grace stage.
	DeletesAt string `json:"deletesAt,omitempty"`
}

func toLeaseDTO(status vm.LeaseStatus) *leaseDTO {
	return &leaseDTO{
		ExpiresAt: status.ExpiresAt.UTC().Format(time.RFC3339),
		Stage:     string(status.Stage),
		Since:     formatOptionalTime(status.Since),
		DeletesAt: formatOptionalTime(status.DeletesAt),
	}
}

func formatOptionalTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}

	return at.UTC().Format(time.RFC3339)
}
