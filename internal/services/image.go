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
