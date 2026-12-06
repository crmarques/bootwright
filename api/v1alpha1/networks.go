package v1alpha1

func init() {
	register(Network, networkSchema)
}

func networkSubnetSchema() *Shape {
	return record(required("cidr", cidr()), field("gateway", ip()))
}

func networkSchema() *Shape {
	libvirt := record(required("providerRef", ref(InfraProvider)), required("bridge", lexical(LexicalBridge)), defaulted("forward", enumeration("nat", "none"), StringValue("nat")), defaulted("hostAddressing", enumeration("static", "none"), StringValue("static")), field("hostAddress", ip()), field("taggedNetworkRefs", set(ref(Network))), field("routedNetworkRefs", set(ref(Network))))
	network := choice(field("libvirt", libvirt))
	network.AllowEmpty = true
	network.Fields = classify(FieldIdentity, append([]Field{required("provided", boolean()), inert(field("description", text()), "network.description", 1), field("vlan", integer("1", "4094")), defaulted("mtu", integer("576", "65536"), IntegerValue("1500")), field("sites", nonemptyArray(set(name()))), field("ipv4", networkSubnetSchema()), field("ipv6", networkSubnetSchema())}, network.Fields...))
	return network
}
