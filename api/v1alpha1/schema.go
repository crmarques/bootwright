package v1alpha1

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
)

type schema = map[string]any

// SchemaView specifies when the schema runs relative to default resolution.
type SchemaView string

const (
	Authored  SchemaView = "authored"
	Effective SchemaView = "effective"
)

// JSONSchema describes complete documents. Use SchemaFor for the editor view.
func JSONSchema(kind Kind) ([]byte, error) { return SchemaFor(kind, Effective) }

// SchemaFor shares field names, enum sets, explicit settings and required
// flags with the decoder. Cross-document constraints need separate checks.
func SchemaFor(kind Kind, view SchemaView) ([]byte, error) {
	if view != Authored && view != Effective {
		return nil, errors.New("unknown schema view")
	}
	kinds := Kinds()
	if kind != "" {
		if kind.Location() == "" {
			return nil, errors.New("unknown kind")
		}
		kinds = []Kind{kind}
	}
	variants := make([]schema, 0, len(kinds))
	for _, k := range kinds {
		mode := schemaMode{policy: k == SessionAccessPolicy}
		env := mode.build(reflect.TypeFor[Object]())
		props := env["properties"].(schema)
		props["kind"] = schema{"const": k}
		props["apiVersion"] = schema{"const": APIVersion}
		mode.authored = view == Authored && k.Location() == Input && k != Environment
		props["spec"] = mode.build(documents[k].spec)
		variants = append(variants, env)
	}
	return json.Marshal(schema{"$schema": "https://json-schema.org/draft/2020-12/schema", "oneOf": variants})
}

type schemaMode struct {
	authored bool
	defaults bool
	policy   bool
}

func (m schemaMode) build(t reflect.Type) schema {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct:
		properties := schema{}
		var required, arms []string
		for _, f := range fields(t) {
			choices := f.choices
			explicit := f.Tag.Get("explicit")
			if m.defaults && explicit != "" {
				if explicit == "*" {
					continue
				}
				except := strings.Split(explicit, ",")
				choices = slices.DeleteFunc(slices.Clone(choices), func(s string) bool { return slices.Contains(except, s) })
			}
			child := m
			if explicit == "*" {
				child.authored = false
			}
			prop := child.build(f.Type)
			if f.Tag.Get("arm") == "true" {
				arms = append(arms, f.name)
			}
			if strings.HasSuffix(f.name, "Refs") {
				prop["uniqueItems"] = true
				prop["items"].(schema)["pattern"] = `\S`
			} else if f.name == "name" || strings.HasSuffix(f.name, "Ref") {
				prop["pattern"] = `\S`
			}
			if len(choices) > 0 {
				prop["enum"] = choices
			}
			if f.optional {
				if !m.policy {
					prop = schema{"anyOf": []schema{prop, {"type": "null"}}}
				}
			} else if !m.defaults && (!m.authored || explicit == "*") {
				required = append(required, f.name)
			}
			properties[f.name] = prop
		}
		obj := schema{"type": "object", "properties": properties, "additionalProperties": false}
		if len(required) > 0 {
			obj["required"] = required
		}
		if !m.defaults {
			if len(arms) > 1 {
				onePresent(obj, arms...)
			}
			m.constrain(t, obj, properties)
		}
		return obj
	case reflect.Slice:
		// Lists replace as a whole. Their entries cannot inherit a second list.
		m.authored = false
		return schema{"type": "array", "items": m.build(t.Elem())}
	case reflect.Map:
		if t == reflect.TypeFor[map[Kind]map[string]any]() {
			kinds := schema{}
			for k, doc := range documents {
				if k != Environment && doc.location == Input {
					kinds[string(k)] = schemaMode{defaults: true}.build(doc.spec)
				}
			}
			return schema{"type": "object", "properties": kinds, "additionalProperties": false}
		}
		m.authored = false
		return schema{"type": "object", "additionalProperties": m.build(t.Elem())}
	case reflect.String:
		return schema{"type": "string"}
	case reflect.Bool:
		return schema{"type": "boolean"}
	case reflect.Int, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint32, reflect.Uint64:
		return schema{"type": "integer"}
	case reflect.Float64:
		return schema{"type": "number"}
	case reflect.Interface:
		return schema{}
	default:
		panic("unsupported API field type " + t.String())
	}
}

// Presence means a non-null selection, consistent with decoding.
func onePresent(obj schema, names ...string) {
	options := make([]schema, 0, len(names))
	for _, name := range names {
		options = append(options, schema{"required": []string{name}, "properties": schema{name: schema{"not": schema{"type": "null"}}}})
	}
	obj["oneOf"] = options
}

func nonNull(s schema) schema {
	if options, ok := s["anyOf"].([]schema); ok {
		return options[0]
	}
	return s
}

func (m schemaMode) constrain(t reflect.Type, obj, props schema) {
	switch t {
	case reflect.TypeFor[MachineSpec]():
		obj["if"] = schema{"required": []string{"os"}, "properties": schema{"os": presentObject("provided")}}
		obj["then"] = schema{"required": []string{"access"}, "properties": schema{"access": schema{"type": "object"}, "hardware": schema{"type": "null"}, "network": schema{"properties": nullFields("configRef", "addresses", "interfaceMatches", "installAddressRef")}}}
		obj["else"] = schema{"required": []string{"hardware"}, "properties": schema{"hardware": schema{"type": "object"}, "access": schema{"type": "null"}, "egressProfileRef": schema{"type": "null"}}}
	case reflect.TypeFor[MachineHardware]():
		onePresent(obj, "hostRef", "providerRef")
		obj["if"] = schema{"required": []string{"hostRef"}, "properties": schema{"hostRef": schema{"type": "string"}}}
		obj["then"] = schema{"required": []string{"rootDisk"}, "properties": schema{"rootDisk": schema{"type": "object"}, "profileRef": schema{"type": "null"}, "nics": schema{"type": "null"}}}
		virtual := nullFields("rootDisk", "firmware", "dataDisks", "maintenanceImageRef")
		if !m.authored {
			virtual["profileRef"] = schema{"type": "string"}
			obj["else"] = schema{"required": []string{"profileRef"}, "properties": virtual}
		} else {
			obj["else"] = schema{"properties": virtual}
		}
	case reflect.TypeFor[OpenShiftPlatform]():
		var conflicts []schema
		options := []string{"baremetal", "vsphere", "none"}
		for i, k := range options {
			for _, other := range options[i+1:] {
				conflicts = append(conflicts, schema{"not": schema{"allOf": []schema{presentObject(k), presentObject(other)}}})
			}
		}
		obj["allOf"] = conflicts
	case reflect.TypeFor[ResourceKind]():
		var pairs []schema
		for _, group := range slices.Sorted(maps.Keys(delegatedKinds)) {
			pairs = append(pairs, schema{"properties": schema{"group": schema{"const": group}, "kind": schema{"enum": delegatedKinds[group]}}})
		}
		obj["oneOf"] = pairs
	case reflect.TypeFor[CephOIDC]():
		props["serviceSpec"] = schema{"anyOf": []schema{(schemaMode{}).build(reflect.TypeFor[cephDashboardOptions]()), {"type": "null"}}}
	case reflect.TypeFor[CephOrchestration]():
		props["services"].(schema)["items"] = publicServiceSchema()
	case reflect.TypeFor[OSRepository]():
		for _, key := range []string{"baseURL", "gpgKeyURL"} {
			nonNull(props[key].(schema))["pattern"] = httpsPattern
		}
	case reflect.TypeFor[BuildTools]():
		for _, key := range []string{"helm", "kustomize"} {
			nonNull(props[key].(schema))["pattern"] = buildToolSelector.String()
		}
	case reflect.TypeFor[TargetSet](), reflect.TypeFor[Selection]():
		if !m.authored {
			onePresent(obj, "names", "selector")
		}
		names := nonNull(props["names"].(schema))
		names["minItems"], names["uniqueItems"] = 1, true
	case reflect.TypeFor[SessionSubject]():
		onePresent(obj, "user", "group")
	case reflect.TypeFor[SessionGrant]():
		onePresent(obj, "exec", "rsh")
		targets := props["targets"].(schema)["items"].(schema)
		targets["properties"].(schema)["kind"] = schema{"enum": sessionTargetKinds}
	case reflect.TypeFor[GitOpsBindingSpec]():
		props["destination"].(schema)["properties"].(schema)["kind"] = schema{"enum": kubernetesTargetKinds}
	case reflect.TypeFor[Requirement]():
		obj["not"] = schema{"required": []string{"onFleet", "onInput"}}
	case reflect.TypeFor[AddonTarget]():
		obj["if"] = schema{"required": []string{"hubRole"}}
		obj["then"] = schema{"properties": schema{"kind": schema{"const": ClusterRefKind}}}
	case reflect.TypeFor[AddonBindingSpec]():
		obj["not"] = schema{"required": []string{"direct", "gitOps"}, "properties": schema{"direct": schema{"type": "object"}, "gitOps": schema{"type": "object"}}}
		props["targets"].(schema)["properties"].(schema)["kind"] = schema{"enum": bindingTargetKinds}
	case reflect.TypeFor[GitServerSpec]():
		onePresent(obj, "managed", "external")
	case reflect.TypeFor[MachineImageSpec]():
		onePresent(obj, "artifact", "url")
		nonNull(props["url"].(schema))["pattern"] = httpsPattern
	case reflect.TypeFor[CephClientSpec]():
		if !m.authored {
			onePresent(obj, "poolRef", "filesystemRef", "subvolumeRef")
		}
	case reflect.TypeFor[KubeVirtProvider]():
		onePresent(obj, "hostClusterRef", "kubeconfigRef")
	case reflect.TypeFor[HostGroup]():
		onePresent(obj, "target", "inputRef")
		nonNull(props["target"].(schema))["const"] = true
	case reflect.TypeFor[SubscriptionInputs]():
		onePresent(obj, "catalogSource", "catalogImage")
	case reflect.TypeFor[CephNFSExportSpec]():
		if !m.authored {
			onePresent(obj, "filesystemRef", "subvolumeRef")
		}
	case reflect.TypeFor[ResourceCheck](), reflect.TypeFor[ConditionCheck]():
		onePresent(obj, "name", "selector")
	case reflect.TypeFor[FieldCheck]():
		target := schema{}
		onePresent(target, "name", "selector")
		obj["allOf"] = []schema{target}
		onePresent(obj, "values", "valueFrom")
	case reflect.TypeFor[KubernetesStep]():
		// A transferable step must remain safe to seed even under direct delivery.
		obj["if"] = schema{"required": []string{"secrets"}, "properties": schema{"secrets": schema{"type": "array"}}}
		obj["then"] = schema{"required": []string{"applyBy"}, "properties": schema{"applyBy": schema{"const": "bootwright"}}}
	case reflect.TypeFor[Step]():
		onePresent(obj, "k8s", "ansible", "placeSecrets")
	case reflect.TypeFor[CapabilityOutput]():
		onePresent(obj, "value", "inputRef", "fromStep")
	case reflect.TypeFor[PlacedSecret]():
		onePresent(obj, "inputRef", "fromStep")
	case reflect.TypeFor[Check](), reflect.TypeFor[FailureCheck]():
		onePresent(obj, "condition", "field", "exists")
	case reflect.TypeFor[ProjectAccess]():
		nonNull(props["admin"].(schema))["const"] = true
		onePresent(obj, "admin", "namespaces")
		obj["if"] = schema{"required": []string{"namespaces"}, "properties": schema{"namespaces": schema{"type": "array"}}}
		obj["then"] = schema{"required": []string{"kinds"}, "properties": schema{"kinds": schema{"type": "array", "minItems": 1}, "namespaces": schema{"minItems": 1}}}
		obj["else"] = schema{"properties": schema{"defaultNamespace": schema{"type": "null"}, "kinds": schema{"type": "null"}}}
		nonNull(props["namespaces"].(schema))["uniqueItems"] = true
		obj["allOf"] = []schema{{
			"if":   schema{"required": []string{"namespaces"}, "properties": schema{"namespaces": schema{"type": "array", "minItems": 2}}},
			"then": schema{"required": []string{"defaultNamespace"}, "properties": schema{"defaultNamespace": schema{"type": "string", "minLength": 1}}},
		}}

	case reflect.TypeFor[SessionAccessPolicySpec]():
		props["grants"].(schema)["maxItems"] = 128
	case reflect.TypeFor[CephRBDImageSpec]():
		props["sizeBytes"].(schema)["minimum"] = 1
	case reflect.TypeFor[SecretGeneration]():
		length := nonNull(props["bytes"].(schema))
		length["minimum"], length["maximum"] = 16, 1024
	}
}

const httpsPattern = "^[Hh][Tt][Tt][Pp][Ss]://[^/?#@\\s]+([/?#][^\\s]*)?$"

func presentObject(name string) schema {
	return schema{"required": []string{name}, "properties": schema{name: schema{"type": "object"}}}
}

func nullFields(keys ...string) schema {
	fields := schema{}
	for _, k := range keys {
		fields[k] = schema{"type": "null"}
	}
	return fields
}

func publicServiceSchema() schema {
	var variants []schema
	mode := schemaMode{}
	placement := mode.build(reflect.TypeFor[cephServicePlacement]())
	onePresent(placement, "label", "hosts")
	for _, kind := range []string{"mon", "mgr", "mds", "rbd-mirror", "crash", "ceph-exporter", "node-exporter", "alertmanager", "osd", "ingress", "mgmt-gateway", "rgw", "prometheus", "grafana", "nfs", "nvmeof", "snmp-gateway"} {
		spec := mode.build(reflect.TypeOf(publicServiceOptions(kind)))
		fields := schema{"service_type": schema{"const": kind}, "service_id": schema{"type": "string"}, "service_name": schema{"type": "string"}, "placement": placement, "spec": spec}
		required := []string{"service_type", "placement"}
		if spec["required"] != nil {
			required = append(required, "spec")
		}
		variants = append(variants, schema{"type": "object", "required": required, "properties": fields, "additionalProperties": false})
	}
	return schema{"oneOf": variants}
}
