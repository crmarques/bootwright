package v1alpha1

// Callers pass a decoded tree, where identities have already been checked.
func objectIndex(objects []Object) map[string]Object {
	index := make(map[string]Object, len(objects))
	for _, o := range objects {
		index[o.Identity()] = o
	}
	return index
}

func lookup[T any](index map[string]Object, kind Kind, name string) (*T, bool) {
	s, ok := index[string(kind)+"/"+name].Spec.(*T)
	return s, ok
}
