package vm

import (
	"context"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/policy"
)

// createFromISO is the ISO creation path: validate, allocate a VMID,
// dispatch CreateVM, and record the audit entry.
func createFromISO(ctx context.Context, policyService *policy.Policy, deps CreateDeps, clusterName string, actor auth.Identity, req CreateRequest) (CreateResult, error) {
	plan, err := planCreate(ctx, policyService, deps, clusterName, req, inheritedDiskLayout{})
	if err != nil {
		return CreateResult{}, err
	}

	free, err := policyService.ReserveResources(ctx, clusterName, actor.Pool, req.Name, 0, plan.sockets*plan.cpuCores, plan.memoryMB, false)
	if err != nil {
		return CreateResult{}, err
	}

	vmid, err := allocateVMID(ctx, deps)
	if err != nil {
		free()
		return CreateResult{}, allocateVMIDError(err)
	}

	spec := buildCreateSpec(actor, req, plan, vmid)
	spec.CPUType = resolveCPUType(ctx, deps.Creator, clusterName)

	finalVMID, upid, err := dispatchISO(ctx, deps, clusterName, spec, req.PrivateNetwork)
	if err != nil {
		free()
		return CreateResult{}, err
	}

	spec.VMID = finalVMID
	result := CreateResult{ReleaseOnFailure: free, Cluster: clusterName, VMID: finalVMID, Name: req.Name, Node: plan.node, UPID: upid}

	deps.Audit.RecordAction(ctx, actor.Username, clusterName, finalVMID, "vm_create")

	return result, nil
}
