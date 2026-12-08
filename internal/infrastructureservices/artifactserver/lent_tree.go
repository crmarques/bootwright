package artifactserver

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type LentTree struct {
	CertificateRef  string
	Media           string
	PublicationPath string
	URL             string
}

type TreeGap int

const (
	TreeLendable TreeGap = iota
	TreeNotStoreMedia
	TreeNoHTTPSEndpoint
	TreeNoCertificate
)

const treePublications = "os/trees"

func TreePublication(profile, ownershipID string) (consumer, object string, err error) {
	if !api.ValidLexical(api.LexicalName, profile) || len(profile) > 63 || ownershipID != "" && !reconciliation.ValidContextOwnershipID(ownershipID) {
		return "", "", refusal("api.value", "the package tree has no safe profile or context incarnation", "bind the tree to its selected profile and context")
	}
	if ownershipID == "" {
		return treePublications, profile, nil
	}
	return treePublications + "/" + profile, ownershipID, nil
}

func LendTree(catalog api.Catalog, profile api.Object, contextName, ownershipID string) (LentTree, TreeGap, error) {
	tree := profile.Spec().Get("installer", "anaconda", "packageSource", "hostedTree")
	media, local := strings.CutPrefix(tree.Get("fromMedia").Text(), "local-media:")
	if !local || media == "" {
		return LentTree{}, TreeNotStoreMedia, nil
	}
	selection := tree.Get("artifactServerEndpoint")
	server, err := Selected(catalog, selection, profile.Identity())
	if err != nil {
		return LentTree{}, TreeLendable, err
	}
	consumer, object, err := TreePublication(profile.Name(), ownershipID)
	if err != nil {
		return LentTree{}, TreeLendable, err
	}
	publication, err := PublicPath(catalog, server, selection, contextName, consumer, object, "tree", profile.Identity())
	if err != nil {
		return LentTree{}, TreeLendable, err
	}
	endpoint, unique, err := uniqueHTTPSEndpoint(catalog, server, selection, profile.Identity())
	if err != nil || !unique {
		return LentTree{}, TreeNoHTTPSEndpoint, err
	}
	certificate := server.Spec().Get("tls", "secretRef").Text()
	if certificate == "" {
		return LentTree{}, TreeNoCertificate, nil
	}
	return LentTree{Media: media, PublicationPath: publication.Path, URL: endpoint + "/" + consumer + "/" + object + "/tree", CertificateRef: certificate}, TreeLendable, nil
}

func uniqueHTTPSEndpoint(catalog api.Catalog, server api.Object, selection api.Value, identity string) (string, bool, error) {
	addressRef := ""
	for _, endpoint := range server.Spec().Get("endpoints").Items() {
		if endpoint.Get("name").Text() == selection.Get("endpointRef").Text() || selection.Get("endpointRef").Text() == "" && server.Spec().Get("endpoints").Len() == 1 {
			addressRef = endpoint.Get("addressRef").Text()
		}
	}
	var candidates []string
	for _, endpoint := range server.Spec().Get("endpoints").Items() {
		if endpoint.Get("addressRef").Text() != addressRef || addressRef == "" {
			continue
		}
		url, err := infrastructureservices.ResolveEndpointURL(catalog, server, endpoint.Get("name").Text(), identity)
		if err != nil {
			return "", false, err
		}
		if strings.HasPrefix(url, "https://") {
			candidates = append(candidates, url)
		}
	}
	slices.Sort(candidates)
	candidates = slices.Compact(candidates)
	if len(candidates) != 1 {
		return "", false, nil
	}
	return candidates[0], true, nil
}
