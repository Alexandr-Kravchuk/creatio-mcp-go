package creatio

import (
	"context"
	"fmt"
)

// designLocalizableString is one culture/value pair of a designer answer.
type designLocalizableString struct {
	CultureName string `json:"cultureName"`
	Value       string `json:"value"`
}

// packageColumnProperties is GetColumnProperties with a package. Own columns win over inherited ones, so source
// tells whether THIS package layer defines the column.
func (c *Client) packageColumnProperties(ctx context.Context, input EntitySchemaColumnPropertiesRequest) (EntitySchemaColumnProperties, error) {
	schema, _, err := c.openPackageSchema(ctx, input.PackageName, input.SchemaName)
	if err != nil {
		return EntitySchemaColumnProperties{}, err
	}
	column, inherited, found := schemaWriteEntFindColumn(schema, input.ColumnName)
	if !found {
		return EntitySchemaColumnProperties{}, fmt.Errorf("Column '%s' was not found in schema '%s'.", input.ColumnName, schema.name())
	}
	source := "own"
	if inherited {
		source = "inherited"
	}
	defValue := packageDefaultValue(column.DefValue)
	var config *DefaultValueConfig
	if defValue != nil {
		config = newDefaultValueConfig(defValue, defValue.Value)
	}
	flatValue := friendlyDefaultValue(config)
	var reference *string
	if column.ReferenceSchema != nil {
		reference = column.ReferenceSchema.Name
	}
	config = c.enrichLookupConstDefault(ctx, config, reference)
	dataValueType := -1 // no type: clio reports a SystemValue caption as unsupported-type
	if column.DataValueType != nil {
		dataValueType = *column.DataValueType
	}
	config = c.enrichSystemValueDefault(ctx, config, dataValueType)
	var defaultSource *string
	if config != nil {
		defaultSource = stringPointer(config.Source)
	}
	packageName := input.PackageName
	if schema.Package != nil && schema.Package.Name != nil {
		packageName = *schema.Package.Name
	}
	return EntitySchemaColumnProperties{
		SchemaName: schema.name(), PackageName: packageName, ColumnName: column.name(), Source: source,
		Title:       schemaWriteEntLocalizableValue(column.Caption, ""),
		Description: schemaWriteEntLocalizableValue(column.Description, ""),
		Type:        schemaWriteEntFriendlyType(column.DataValueType), Required: column.RequirementType != 0, Indexed: column.Indexed,
		Cloneable: column.IsValueCloneable, TrackChanges: &column.IsTrackChangesInDB, DefaultValueSource: defaultSource,
		DefaultValue: flatValue, ReferenceSchemaName: reference, SimpleLookup: column.List,
		Cascade: column.CascadeConnection, DoNotControlIntegrity: &column.DoNotControlIntegrity, MultilineText: column.MultiLineText,
		LocalizableText: &column.LocalizableText, AccentInsensitive: column.AccentInsensitive,
		Masked: column.ValueMasked || column.Masked, FormatValidated: column.FormatValidated,
		UseSeconds: column.UseSeconds, DefaultValueConfig: config, UsageType: friendlyUsageType(column.UsageType),
	}, nil
}

// packageDefaultValue gives the designer's default the shape newDefaultValueConfig reads.
func packageDefaultValue(value *schemaWriteEntDefValue) *runtimeDefaultValue {
	if value == nil {
		return nil
	}
	result := &runtimeDefaultValue{ValueSourceType: value.ValueSourceType, Value: value.Value,
		SequencePrefix: value.SequencePrefix, SequenceNumberOfChars: value.SequenceNumberOfChars}
	if value.ValueSource != nil {
		result.ValueSource, _ = schemaWriteEntMarshal(*value.ValueSource)
	}
	return result
}
