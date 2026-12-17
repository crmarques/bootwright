package services

import (
	"net/url"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

var unknownImage = diagnostics.ErrContentUnavailable.Detail("unresolved service image")

// ServiceImage returns the requested image and the HTTPS route used
// by the host to obtain it. The registry never receives proxy credentials.
func (d *Managed) ServiceImage() (string, string, []string) {
	route := d.request["egress"].(map[string]any)
	proxy, _ := route["httpsProxy"].(string)
	bypass, _ := route["noProxy"].([]string)
	return d.request["image"].(string), proxy, bypass
}

func (d *Managed) PinImage(pin string) error {
	image := d.request["image"].(string)
	if pinnedImage.MatchString(image) {
		if pin != "" && pin != image {
			return unknownImage
		}
		return nil
	}
	tag := strings.LastIndexByte(image, ':')
	if tag <= strings.LastIndexByte(image, '/') || tag == len(image)-1 || image[tag+1:] == "latest" || !pinnedImage.MatchString(pin) || !strings.HasPrefix(pin, image[:tag]+"@sha256:") {
		return unknownImage
	}
	if u, err := url.Parse("https://" + image); err != nil || u.User != nil || u.Hostname() == "" {
		return unknownImage
	}
	d.request["image"] = pin
	d.source = image + " (" + pin + ")"
	return nil
}

func registryHost(image string) string {
	host, _, _ := strings.Cut(image, "/")
	return host
}

// A pull of an operator-chosen image borrows the registry's login and trust
// anchor for that one pull and never persists them (SERVICES-68).
func (d *Managed) imageMaterial() (map[string][]byte, error) {
	lent := map[string][]byte{}
	if d.imageLogin == "" && d.imageTrust == "" {
		return lent, nil
	}
	if d.credentials == nil {
		return nil, unfit
	}
	if d.imageLogin != "" {
		login, _, err := d.credentials(d.imageLogin, "")
		if err != nil {
			return nil, err
		}
		switch {
		case len(login[".dockerconfigjson"]) != 0:
			lent["imageAuth"] = login[".dockerconfigjson"]
		case len(login["username"]) != 0 && len(login["password"]) != 0:
			lent["imageUsername"], lent["imagePassword"] = login["username"], login["password"]
		default:
			return nil, PendingCredential
		}
	}
	if d.imageTrust != "" {
		trust, _, err := d.credentials(d.imageTrust, "")
		if err != nil {
			return nil, err
		}
		if len(trust["ca.crt"]) == 0 {
			return nil, PendingCredential
		}
		lent["imageTrust"] = trust["ca.crt"]
	}
	return lent, nil
}
