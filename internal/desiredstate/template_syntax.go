package desiredstate

import (
	"slices"
	"strings"
)

var templateDelimiters = []string{"{{", "{%", "{#"}

// Ansible decodes a mapping with one of these keys as a typed value. Such a
// mapping cannot be handed to an adapter as ordinary desired-state data.
var ansibleReservedMappingKeys = []string{"__ansible_type", "__ansible_unsafe", "__ansible_vault"}

func AnsibleReservedMappingKey(key string) bool {
	return slices.Contains(ansibleReservedMappingKeys, key)
}

func AnsibleReservedMappingKeys() []string {
	return slices.Clone(ansibleReservedMappingKeys)
}

// FirstTemplateDelimiter finds the first Jinja expression, statement or
// comment opener in authored or composed data.
func FirstTemplateDelimiter(text string) (string, int) {
	marker, first := "", -1
	for _, delimiter := range templateDelimiters {
		if index := strings.Index(text, delimiter); index >= 0 && (first < 0 || index < first) {
			marker, first = delimiter, index
		}
	}
	return marker, first
}
