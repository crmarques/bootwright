package providers

type cephDistribution struct {
	Repository       string
	LicenceRequired  bool
	CallHomeEndpoint string
}

var ibmCeph = cephDistribution{
	Repository:       "https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/9/rhel9/x86_64",
	LicenceRequired:  true,
	CallHomeEndpoint: "https://esupport.ibm.com/connect/api/v1",
}

// The only distribution Bootwright installs. A second one adds a selector here.
func currentCephDistribution() cephDistribution { return ibmCeph }
