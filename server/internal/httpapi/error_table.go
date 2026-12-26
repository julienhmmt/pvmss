package httpapi

import (
	"errors"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/vm"
)

// errorAnswer is the response to one known domain error.
type errorAnswer struct {
	err    error
	status int
	code   string
	// message is the text the client gets. Empty means the error's own text,
	// except that transport failures never reach the client.
	message string
	// log records the error on the access-log line under this text, for the
	// answers that hide its cause.
	log string
}

// errorTable maps domain errors to responses. The first match wins.
type errorTable []errorAnswer

func (table errorTable) find(err error) (errorAnswer, bool) {
	for _, answer := range table {
		if errors.Is(err, answer.err) {
			if answer.message == "" {
				answer.message = safeClientMessage(err, msgClusterUnavailable)
			}

			return answer, true
		}
	}

	return errorAnswer{}, false
}

// write answers a known error and reports whether it did.
func (table errorTable) write(w http.ResponseWriter, err error) bool {
	answer, ok := table.find(err)
	if !ok {
		return false
	}

	if answer.log != "" {
		SetErrorMsg(w, answer.log, err)
	}

	writeAPIError(w, answer.status, answer.code, answer.message)

	return true
}

// msgInvalidVMName explains the name rule.
const msgInvalidVMName = "name must be a valid hostname (lowercase alphanumeric and hyphen, no leading/trailing hyphen, max 63 chars)"

var (
	// invalidVMName is shared by the operations that name a VM or a template.
	invalidVMName = errorAnswer{err: vm.ErrInvalidName, status: http.StatusBadRequest, code: "invalid_name", message: msgInvalidVMName}
	// policyUnavailable is shared by the operations that read the policy.
	policyUnavailable = errorAnswer{err: policy.ErrUnavailable, status: http.StatusServiceUnavailable, code: "policy_unavailable", message: msgPolicyUnavailable}
	// clusterVMMissing: the inventory knows the VM but Proxmox does not.
	clusterVMMissing = errorAnswer{err: cluster.ErrNotFound, status: http.StatusBadGateway, code: codeClusterError, message: msgClusterRejected}
	// clusterVMMissingLogged is clusterVMMissing for writes, with the cause logged.
	clusterVMMissingLogged = errorAnswer{err: cluster.ErrNotFound, status: http.StatusBadGateway, code: codeClusterError, message: msgClusterRejected, log: "cluster writer: VM not found after Resolve"}
	vmRunning              = errorAnswer{err: cluster.ErrVMRunning, status: http.StatusConflict, code: "vm_running", message: msgVMRunning}
)

// vmAccessErrors answers the ownership check every VM operation starts with.
var vmAccessErrors = errorTable{
	{err: vm.ErrForbidden, status: http.StatusForbidden, code: "forbidden", message: msgNotYourVM},
	{err: vm.ErrNotFound, status: http.StatusNotFound, code: "not_found", message: msgVMNotFound},
}

// writeVMError answers a failed VM operation: the ownership check, the
// operation's own errors, then a refusal from Proxmox with its message
// (ADR 0002). Anything else is a 500 logged under failure.
func writeVMError(w http.ResponseWriter, err error, known errorTable, failure string) {
	if vmAccessErrors.write(w, err) || known.write(w, err) || writeClusterRejection(w, err) {
		return
	}

	writeInternalError(w, failure, err)
}
