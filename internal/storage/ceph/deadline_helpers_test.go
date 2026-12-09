package ceph

import (
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var (
	nativeCall           = coreBudgets.NativeCallSeconds
	bootstrapCall        = coreBudgets.BootstrapCallSeconds
	readinessWait        = coreBudgets.ReadinessWaitSeconds
	hostPackagesCall     = coreBudgets.HostPackagesSeconds
	hostCallSlack        = coreBudgets.MarginSeconds
	hostRoleStepOverhead = coreBudgets.HostRoleStepSeconds
)

func deadlineOf(bound lifecycle.Bound, err error) (time.Duration, error) {
	if err != nil {
		return 0, err
	}
	return bound.Deadline(), nil
}

func cephDeadline(r Request, operation string) (time.Duration, error) {
	return deadlineOf(coreBound(r, operation))
}

func gatewayDeadline(r Request, operation string) (time.Duration, error) {
	return deadlineOf(gatewayBound(r, operation))
}

func replicationDeadline(r ReplicationRequest, operation string) time.Duration {
	deadline, _ := deadlineOf(replicationBound(r, operation))
	return deadline
}

func clusterApplyDeadline(hosts int) time.Duration {
	return clusterBound(coreBudgets, hosts, false).Deadline()
}

func applyDeadline(hosts int, stretch bool) time.Duration {
	return clusterBound(coreBudgets, hosts, stretch).Deadline()
}

func hostDeadline(operation string) time.Duration {
	deadline, _ := deadlineOf(hostBound(HostRequest{Cluster: ClusterScope{Budgets: coreBudgets}, ImagesSeconds: hostImagesBudget}, operation, false))
	return deadline
}

func hostRoleMargin() int { return maxHostRoleSteps() * coreBudgets.HostRoleStepSeconds }

func smbDeadline(r SMBRequest, operation string) (time.Duration, error) {
	return deadlineOf(smbBound(r, operation))
}
