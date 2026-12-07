package ansiblerunner

import "github.com/crmarques/bootwright/internal/diagnostics"

var adapterFaultAdapterDns = diagnostics.Stop{
	Code:      "runner.adapter-dns",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseEnvironment,
	Recovery:  diagnostics.RecoveryFixThenRepeat,
	Fault:     diagnostics.FaultDNS,
	Meaning:   "the adapter could not resolve the network endpoint",
	Remedy:    "restore DNS resolution of the endpoint, then repeat the operation",
}

var adapterFaultAdapterUnreachable = diagnostics.Stop{
	Code:      "runner.adapter-unreachable",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseEnvironment,
	Recovery:  diagnostics.RecoveryFixThenRepeat,
	Fault:     diagnostics.FaultUnreachable,
	Meaning:   "the adapter could not establish or keep a connection to the network endpoint",
	Remedy:    "restore the adapter's route to the endpoint, then repeat the operation",
}

var adapterFaultAdapterTimeout = diagnostics.Stop{
	Code:      "runner.adapter-timeout",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseEnvironment,
	Recovery:  diagnostics.RecoveryFixThenRepeat,
	Fault:     diagnostics.FaultTimeout,
	Meaning:   "the network endpoint did not answer within the adapter's request budget",
	Remedy:    "restore a timely response from the endpoint, then repeat the operation",
}

var adapterFaultAdapterCertificate = diagnostics.Stop{
	Code:      "runner.adapter-certificate",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseEnvironment,
	Recovery:  diagnostics.RecoveryFixThenRepeat,
	Fault:     diagnostics.FaultCertificate,
	Meaning:   "the adapter could not verify the network endpoint's certificate",
	Remedy:    "restore a certificate the declared trust verifies, then repeat the operation",
}

var adapterFaultAdapterCredential = diagnostics.Stop{
	Code:      "runner.adapter-credential",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseEnvironment,
	Recovery:  diagnostics.RecoveryFixThenRepeat,
	Fault:     diagnostics.FaultCredential,
	Meaning:   "the network endpoint refused the adapter's credential or its access",
	Remedy:    "restore the declared credential and its required access, then repeat the operation",
}

var adapterFaultAdapterProxy = diagnostics.Stop{
	Code:      "runner.adapter-proxy",
	Level:     diagnostics.LevelAdapterRun,
	Certainty: diagnostics.CertaintyPossible,
	Cause:     diagnostics.CauseEnvironment,
	Recovery:  diagnostics.RecoveryFixThenRepeat,
	Fault:     diagnostics.FaultProxy,
	Meaning:   "the adapter could not complete the declared proxy connection",
	Remedy:    "restore access through the declared proxy, then repeat the operation",
}

var transportStops = []diagnostics.Stop{
	adapterFaultAdapterDns,
	adapterFaultAdapterUnreachable,
	adapterFaultAdapterTimeout,
	adapterFaultAdapterCertificate,
	adapterFaultAdapterCredential,
	adapterFaultAdapterProxy,
}
