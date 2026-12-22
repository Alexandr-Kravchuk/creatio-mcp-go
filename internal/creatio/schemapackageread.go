package creatio

// The package-layer side of get-entity-schema-properties and get-entity-schema-column-properties: clio's
// RemoteEntitySchemaColumnManager resolves the package, then opens the schema as that package sees it through
// the schema designer (GetSchemaDesignItem with useFullHierarchy=false). Both reads share the write tools'
// loader, so a schema the designer cannot open is explained with the same text everywhere.

import "context"

// openPackageSchema is ResolvePackage followed by LoadSchema with DependencyDiagnosis.Report. It only reads.
func (c *Client) openPackageSchema(ctx context.Context, packageName, schemaName string) (*schemaWriteEntSchema, pkgWriteInstalledPackage, error) {
	run := c.schemaWriteEntNewRun(ctx, nil)
	pkg, err := run.resolvePackage(packageName)
	if err != nil {
		return nil, pkg, err
	}
	schema, err := run.loadSchema(schemaName, pkg, true)
	return schema, pkg, err
}

// packageSchemaProperties is GetSchemaProperties with a package: own columns first, then the inherited ones,
// both in the designer's order. Every schema-level field the merged view answers with null has a value here.
func (c *Client) packageSchemaProperties(ctx context.Context, input EntitySchemaPropertiesRequest) (EntitySchemaProperties, error) {
	schema, pkg, err := c.openPackageSchema(ctx, input.PackageName, input.SchemaName)
	if err != nil {
		return EntitySchemaProperties{}, err
	}
	packageName := pkg.Name
	if schema.Package != nil && schema.Package.Name != nil {
		packageName = *schema.Package.Name
	}
	var parent, primary, primaryDisplay *string
	if schema.ParentSchema != nil {
		parent = schema.ParentSchema.Name
	}
	if schema.PrimaryColumn != nil {
		primary = schema.PrimaryColumn.Name
	}
	if schema.PrimaryDisplayColumn != nil {
		primaryDisplay = schema.PrimaryDisplayColumn.Name
	}
	indexes := len(schema.Indexes)
	columns := make([]EntitySchemaPropertyColumn, 0, len(schema.Columns)+len(schema.InheritedColumns))
	for _, group := range []struct {
		source  string
		columns []*schemaWriteEntColumn
	}{{"own", schema.Columns}, {"inherited", schema.InheritedColumns}} {
		for _, column := range group.columns {
			if column == nil || (input.RequiredOnly && column.RequirementType == 0) {
				continue
			}
			var reference *string
			if column.ReferenceSchema != nil {
				reference = column.ReferenceSchema.Name
			}
			columns = append(columns, EntitySchemaPropertyColumn{
				Name: column.name(), UID: column.UID.String(), Source: group.source,
				Title:       schemaWriteEntLocalizableValue(column.Caption, ""),
				Description: schemaWriteEntLocalizableValue(column.Description, ""),
				Type:        schemaWriteEntFriendlyType(column.DataValueType), Required: column.RequirementType != 0,
				Indexed: column.Indexed, ReferenceSchemaName: reference,
			})
		}
	}
	return EntitySchemaProperties{
		Name: schema.name(), Title: schemaWriteEntLocalizableValue(schema.Caption, ""),
		Description: schemaWriteEntLocalizableValue(schema.Description, ""),
		PackageName: packageName, ParentSchemaName: parent, ExtendParent: schema.ExtendParent,
		PrimaryColumnName: primary, PrimaryDisplayColumnName: primaryDisplay,
		OwnColumnCount: len(schema.Columns), InheritedColumnCount: len(schema.InheritedColumns), IndexesCount: &indexes,
		TrackChangesInDB: schema.IsTrackChangesInDB, DBView: schema.IsDBView, SSPAvailable: &schema.IsSSPAvailable,
		Virtual: schema.IsVirtual, UseRecordDeactivation: &schema.UseRecordDeactivation,
		ShowInAdvancedMode:        schema.ShowInAdvancedMode,
		AdministratedByOperations: schema.AdministratedByOperations,
		AdministratedByColumns:    schema.AdministratedByColumns,
		AdministratedByRecords:    schema.AdministratedByRecords,
		UseDenyRecordRights:       &schema.UseDenyRecordRights, UseLiveEditing: &schema.UseLiveEditing,
		Columns: columns,
	}, nil
}
