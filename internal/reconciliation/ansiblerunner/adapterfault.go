package ansiblerunner

import "github.com/crmarques/bootwright/internal/diagnostics"

func adapterFault(code string, fault diagnostics.Fault, meaning, remedy string) diagnostics.Stop {
	return diagnostics.Stop{Code: code, Level: diagnostics.LevelAdapterRun,
		Certainty: diagnostics.CertaintyPossible, Cause: diagnostics.CauseEnvironment,
		Fault: fault, Recovery: diagnostics.RecoveryFixThenRepeat, Meaning: meaning, Remedy: remedy}
}

var transportStops = []diagnostics.Stop{
	adapterFault("runner.adapter-dns", diagnostics.FaultDNS, "the adapter could not resolve the network endpoint",
		"restore DNS resolution of the endpoint, then repeat the operation"),
	adapterFault("runner.adapter-unreachable", diagnostics.FaultUnreachable, "the adapter could not establish or keep a connection to the network endpoint",
		"restore the adapter's route to the endpoint, then repeat the operation"),
	adapterFault("runner.adapter-timeout", diagnostics.FaultTimeout, "the network endpoint did not answer within the adapter's request budget",
		"restore a timely response from the endpoint, then repeat the operation"),
	adapterFault("runner.adapter-certificate", diagnostics.FaultCertificate, "the adapter could not verify the network endpoint's certificate",
		"restore a certificate the declared trust verifies, then repeat the operation"),
	adapterFault("runner.adapter-credential", diagnostics.FaultCredential, "the network endpoint refused the adapter's credential or its access",
		"restore the declared credential and its required access, then repeat the operation"),
	adapterFault("runner.adapter-proxy", diagnostics.FaultProxy, "the adapter could not complete the declared proxy connection",
		"restore access through the declared proxy, then repeat the operation"),
}
