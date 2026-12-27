// Package input reads the files of an input repository and gives the objects in them, checked and complete.
//
//	set, err := definition.Load(bootwright.Files, repository)
//	model, err := input.Load(repository, set, validateOfTheExtensions, orderOfTheUnits)
//
// The repository is a folder (os.DirFS) or a commit, whatever gives its files as an fs.FS. Load runs the first six
// stages of INPUT-8, then the ones of the caller. A Stage gets the whole model and gives what is wrong, best made with
// Object.Wrong, which knows the file and the line of a field. The error of Load holds all findings (fail.All). There is
// no model beside an error.
//
// # Objects
//
//	cluster := model.Object("StorageCluster", "store")
//	model.Objects("Machine", "BareMetalHost")        // ordered by kind and name; all of them without a name of a kind
//	cluster.Spec                                     // with every default, as plain values
//	cluster.Get("spec.nodes[0].machineRef")          // or Text for a string; a key works too: spec.pools[name=a].size
//	cluster.Built()                                  // does Bootwright build it, or only read of it?
//	cluster.Implementation("StorageCluster")         // of its extension; Folders says where the program is
//	cluster.References                               // each name in the spec that leads to an object, with its field
//	cluster.Needs                                    // the capabilities that it waits for, and where
//	cluster.Origin("spec.ntp[0].serverRef")          // the file, the line and the path that gave the value
//
// A Reference with Order makes a unit wait, one with Exclusive is never used by two units at a time.
//
// # Add-ons
//
//	for _, run := range model.Runs {                 // one add-on on one target
//		run.ID()                                     // AddonBinding/storage on KubernetesCluster/west
//		run.Inputs["class"]                          // Value, Object, or From and Output for that of another run
//	}
//	model.Targets(engine)                            // the clusters of a GitOpsEngine or an AddonBinding
//
// A target or an object of an input can be a ClusterGroup, which stands for its members (GROUPS-4). One function hides the
// difference:
//
//	run.Target.StandsFor()                           // the members, the primary first, or only the cluster itself
//	run.On(cluster)                                  // is it the target, or a member of it?
//	model.RunsFor(binding, run.Target)               // the runs that `from` or `dependsOn` means: one, or one per member
//
// # The lock and capture
//
//	form := model.Input(object)                      // or run.Input(): what the unit is built from, for its record
//	definition.Digest(form)
//	input.Changes(recorded, form)                    // each field that differs, with both values
//	object.Differences("spec.nodes", real)           // what `read` of an implementation found, against the input
//
// Changes takes two such forms, also when one comes from the JSON of a record (definition.Decode). No value in them
// is secret: a Secret object never holds its value.
//
// To write a real value into the input, ask Origin where the present one stands, and give this place and the new
// value to yamltext.Edit. A value whose Source is FromDefinition stands nowhere yet: add it to the object.
//
// # Secrets in Git
//
// Load refuses a secret in `gitops-repos/` and `addons/`. FindSecrets does the same for any folder, for example for
// what goes to a platform repository.
//
// # A new relation between objects
//
// Write a function like those in relate.go and add a line with the rule, its code and the kinds that it reads to the
// list `relations`.
package input
