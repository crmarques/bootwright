// Package kube talks to the API of one Kubernetes cluster over HTTPS, with the login of a kubeconfig. It knows objects
// as plain values, and no product.
//
//	cluster, err := kube.Connect(kubeconfig)
//	err = cluster.Administrator(ctx)                 // the login may do everything
//	live, err := cluster.Get(ctx, ref)               // nil only when the API proves that there is none
//	live, err = cluster.Apply(ctx, object, manager)  // one server-side apply with force
//	err = cluster.Delete(ctx, ref, uid)              // exactly this one, never a new one with the same name
//
// Every error of an answer is an *Error. One with Again can go away by itself, and Retry waits for that (ADDONS-33):
//
//	err = kube.Retry(ctx, func() error {
//		live, err := cluster.Get(ctx, ref)
//		if err != nil {
//			return err
//		}
//		return kube.NotYet(kube.Condition(live, "Ready", "True")) // an empty text is no error
//	})
package kube
