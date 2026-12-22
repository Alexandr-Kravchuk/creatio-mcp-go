package creatio

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// schemaTransferDataFile is the payload of the platform exporter: the only file of a bundle an import writes.
const schemaTransferDataFile = "schema-data.json"

// schemaBundleIdentity names a schema; nil is a member that is absent, which "" is not.
type schemaBundleIdentity struct{ name, uid, manager *string }

type schemaBundle struct {
	schemaBundleIdentity
	data string
}

// schemaTransferMember is a scalar member of an object as text; a container or null reads as absent, as clio's
// SchemaBundleStore.ReadString does (jnode.str panics on a container).
func schemaTransferMember(node *jnode, key string) *string {
	if value := node.get(key); value != nil && value.kind != jkObject && value.kind != jkArray {
		return value.stringValue()
	}
	return nil
}

func schemaTransferValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func schemaTransferText(node *jnode, key string) string {
	return schemaTransferValue(schemaTransferMember(node, key))
}

func schemaTransferOrUnknown(value string) string {
	if strings.TrimSpace(value) == "" {
		return "<unknown>"
	}
	return value
}

// schemaTransferSame compares two names or two uIds; the uIds of one schema may be written in different forms.
func schemaTransferSame(left, right string) bool {
	leftUID, leftIsUID := parseGUID(left)
	rightUID, rightIsUID := parseGUID(right)
	if leftIsUID && rightIsUID {
		return strings.EqualFold(leftUID, rightUID)
	}
	return strings.EqualFold(strings.TrimSpace(left), strings.TrimSpace(right))
}

// schemaTransferDisagree tells whether two values are known to differ: a blank one is not known.
func schemaTransferDisagree(left, right string) bool {
	return strings.TrimSpace(left) != "" && strings.TrimSpace(right) != "" && !schemaTransferSame(left, right)
}

// readSchemaBundle is clio's SchemaBundleStore.Read. The payload names the schema, because it is what the import
// writes; descriptor.json fills in what the payload does not say and must not contradict it. A payload that cannot
// be read is still imported when the descriptor names the schema: the platform, not the client, has to read it, and
// its exporter does write payloads that no JSON parser accepts (see parseNewtonsoftObject).
func readSchemaBundle(path string) (schemaBundle, error) {
	directory := path
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		path = filepath.Join(path, schemaTransferDataFile)
	} else if directory = filepath.Dir(path); directory == "." && !strings.ContainsAny(path, `/\`) {
		directory = "" // a bare file name: clio looks for no descriptor
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return schemaBundle{}, fmt.Errorf("'%s' was not found. Point import at a bundle folder produced by 'clio export-schema', or directly at its %s.", path, schemaTransferDataFile)
	}
	bundle := schemaBundle{data: strings.TrimPrefix(string(raw), "\uFEFF")}
	if strings.TrimSpace(bundle.data) == "" {
		return schemaBundle{}, fmt.Errorf("'%s' is empty.", path)
	}
	if payload, err := parseNewtonsoftObject(bundle.data); err == nil {
		bundle.schemaBundleIdentity = schemaBundleIdentity{schemaTransferMember(payload, "Name"), schemaTransferMember(payload, "UId"), schemaTransferMember(payload, "ManagerName")}
	}
	descriptor := readSchemaBundleDescriptor(directory)
	if descriptor == nil {
		return bundle, nil
	}
	var differences []string
	for _, field := range []struct {
		key               string
		described, actual *string
	}{{"schemaName", descriptor.name, bundle.name}, {"schemaUId", descriptor.uid, bundle.uid}, {"managerName", descriptor.manager, bundle.manager}} {
		if described, actual := schemaTransferValue(field.described), schemaTransferValue(field.actual); schemaTransferDisagree(described, actual) {
			differences = append(differences, fmt.Sprintf("%s is '%s' in descriptor.json but '%s' in %s", field.key, described, actual, schemaTransferDataFile))
		}
	}
	if len(differences) > 0 {
		return schemaBundle{}, fmt.Errorf("The descriptor.json of this bundle describes a different schema than its %s: %s. '%s' is what the import writes, so the mismatch is refused rather than importing under one identity while reporting another. Remove or correct descriptor.json — it is provenance only and import reads the payload without it.", schemaTransferDataFile, strings.Join(differences, "; "), path)
	}
	for _, field := range []struct{ target, fallback **string }{{&bundle.name, &descriptor.name}, {&bundle.uid, &descriptor.uid}, {&bundle.manager, &descriptor.manager}} {
		if *field.target == nil {
			*field.target = *field.fallback
		}
	}
	return bundle, nil
}

// readSchemaBundleDescriptor returns nil for a descriptor that is absent or damaged: it is provenance, and must not
// block an import whose payload is intact. Damaged is what System.Text.Json refuses for clio's class: a member that
// is not a string, or an export time that is not an ISO 8601 date.
func readSchemaBundleDescriptor(directory string) *schemaBundleIdentity {
	if directory == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(directory, "descriptor.json"))
	if err != nil {
		return nil
	}
	node, err := parseJNode(bytes.TrimPrefix(raw, []byte("\uFEFF")))
	if err != nil || !node.isObject() {
		return nil
	}
	for _, key := range []string{"schemaName", "schemaUId", "caption", "managerName", "sourcePackageName", "sourceEnvironmentUrl", "clioVersion"} {
		if value := node.get(key); value != nil && value.kind != jkString && value.kind != jkNull {
			return nil
		}
	}
	if exported := node.get("exportedOnUtc"); exported != nil && (exported.kind != jkString || !schemaTransferIsDate(exported.text)) {
		return nil
	}
	return &schemaBundleIdentity{schemaTransferMember(node, "schemaName"), schemaTransferMember(node, "schemaUId"), schemaTransferMember(node, "managerName")}
}

func schemaTransferIsDate(text string) bool {
	for _, layout := range []string{"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04Z07:00", "2006-01-02T15:04", "2006-01-02"} {
		if _, err := time.Parse(layout, text); err == nil {
			return true
		}
	}
	return false
}

// schemaTransferPlan says what the import would do, and refuses to add a layer nobody asked for or to replace a
// schema that is not the one in the bundle.
func schemaTransferPlan(bundle schemaBundleIdentity, pkg string, layers *jnode, allowNewLayer bool) (string, error) {
	name, uid, manager := schemaTransferValue(bundle.name), schemaTransferValue(bundle.uid), schemaTransferValue(bundle.manager)
	if !layers.isArray() || len(layers.items) == 0 {
		return fmt.Sprintf("Plan: CREATE schema '%s' in package '%s' (it does not exist yet).", name, pkg), nil
	}
	var owners, owned []string
	seen := map[string]bool{}
	same := false
	for _, layer := range layers.items {
		owner := schemaTransferText(layer, "packageName")
		if key := strings.ToUpper(owner); !seen[key] {
			seen[key] = true
			owners = append(owners, "'"+owner+"'")
		}
		if strings.EqualFold(owner, pkg) {
			layerUID, layerManager := schemaTransferText(layer, "schemaUId"), schemaTransferText(layer, "managerName")
			owned = append(owned, fmt.Sprintf("uId=%s (manager %s)", schemaTransferOrUnknown(layerUID), schemaTransferOrUnknown(layerManager)))
			same = same || !schemaTransferDisagree(uid, layerUID) && !schemaTransferDisagree(manager, layerManager)
		}
	}
	switch {
	case len(owned) > 0 && strings.TrimSpace(uid) == "":
		return "", fmt.Errorf("Package '%s' already owns a schema named '%s', but this bundle carries no uId, so it cannot be confirmed to be that same schema. A REPLACE is only safe once the identity matches, so it is refused rather than reported as one. Re-export the schema from the source environment so its %s carries a UId, or import into a package that does not own this name.", pkg, name, schemaTransferDataFile)
	case len(owned) > 0 && !same:
		return "", fmt.Errorf("Package '%s' already owns a schema named '%s', but it is not the one in this bundle: the bundle carries uId=%s (manager %s) while '%s' owns %s. Importing would not replace that layer — the platform preserves the bundle's uId, so it would add a second row with the same name in the same package, which the IU_Name_Manager_Package index rejects. Import into a package that does not own this name, or delete the conflicting schema first.", pkg, name, uid, schemaTransferOrUnknown(manager), pkg, strings.Join(owned, ", "))
	case len(owned) > 0:
		return fmt.Sprintf("Plan: REPLACE schema '%s' in package '%s'.", name, pkg), nil
	case !allowNewLayer:
		return "", fmt.Errorf("Schema '%s' already exists in package(s) %s, not in '%s'. Importing it here would create an additional layer. Re-run with --package-name of the owning package to replace it, or with --allow-new-layer to create the layer deliberately.", name, strings.Join(owners, ", "), pkg)
	}
	return fmt.Sprintf("Plan: add a NEW LAYER of schema '%s' in package '%s'; it already exists in %s.", name, pkg, strings.Join(owners, ", ")), nil
}

// schemaTransferDescriptor is clio's SchemaBundleDescriptor as System.Text.Json writes it: the members in this
// order, an absent one as null.
func (c *Client) schemaTransferDescriptor(schema *jnode) []byte {
	descriptor := newObject()
	member := func(key, source string) {
		var value *jnode
		if text := schemaTransferMember(schema, source); text != nil {
			value = newString(*text)
		}
		descriptor.set(key, value)
	}
	member("schemaName", "schemaName")
	member("schemaUId", "schemaUId")
	member("caption", "caption")
	member("managerName", "managerName")
	member("sourcePackageName", "packageName")
	descriptor.set("sourceEnvironmentUrl", newString(c.config.BaseURL))
	descriptor.set("exportedOnUtc", newString(time.Now().UTC().Truncate(100*time.Nanosecond).Format(time.RFC3339Nano)))
	descriptor.set("clioVersion", newString(ClioVersion))
	return schemaTransferIndent(descriptor.stjJSON())
}

// schemaTransferWriteProjections writes the views of a payload that a reviewer reads: the metadata, the properties
// and one file of localizable values per culture. A payload that cannot be read has none.
func schemaTransferWriteProjections(directory, data string) error {
	payload, err := parseNewtonsoftObject(data)
	if err != nil {
		return nil
	}
	if metadata := schemaTransferText(payload, "MetaData"); strings.TrimSpace(metadata) != "" {
		content := []byte(metadata)
		if node, err := parseNewtonsoftObject(metadata); err == nil {
			content = schemaTransferIndent(node.newtonsoftJSON())
		}
		if err := os.WriteFile(filepath.Join(directory, "metadata.json"), content, 0600); err != nil {
			return err
		}
	}
	if properties := payload.get("Properties"); properties != nil {
		if err := os.WriteFile(filepath.Join(directory, "properties.json"), schemaTransferIndent(properties.newtonsoftJSON()), 0600); err != nil {
			return err
		}
	}
	values := payload.get("LocalizableValues")
	if !values.isArray() || len(values.items) == 0 {
		return nil
	}
	resources := filepath.Join(directory, "resources")
	if err := os.Mkdir(resources, 0755); err != nil {
		return err
	}
	var cultures []string
	buckets := map[string]*jnode{}
	for _, value := range values.items {
		culture := "unknown"
		if text := schemaTransferMember(value, "Culture"); text != nil {
			culture = *text
		}
		key := strings.ToUpper(culture)
		if buckets[key] == nil {
			buckets[key] = newArray()
			cultures = append(cultures, culture)
		}
		buckets[key].items = append(buckets[key].items, value)
	}
	for _, culture := range cultures {
		if strings.ContainsAny(culture, `/\`) {
			return errors.New("a culture name contains a path separator") // it would leave the bundle folder
		}
		if err := os.WriteFile(filepath.Join(resources, "resource."+culture+".json"), schemaTransferIndent(buckets[strings.ToUpper(culture)].newtonsoftJSON()), 0600); err != nil {
			return err
		}
	}
	return nil
}

// schemaTransferIndent lays compact JSON out as both .NET serializers do, with the platform's line ending.
func schemaTransferIndent(compact []byte) []byte {
	var buffer bytes.Buffer
	if json.Indent(&buffer, compact, "", "  ") != nil {
		return compact
	}
	if runtime.GOOS == "windows" {
		return bytes.ReplaceAll(buffer.Bytes(), []byte("\n"), []byte("\r\n"))
	}
	return buffer.Bytes()
}
