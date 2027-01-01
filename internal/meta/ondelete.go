package meta

// The values of `onDelete` on a Link or a Dynamic Link.
const (
	OnDeleteBlock   = "block"
	OnDeleteSetNull = "setNull"
	OnDeleteCascade = "cascade"
)

// DeleteRule is the field's onDelete, with the default spelled out.
func (f *Field) DeleteRule() string {
	if f.OnDelete == "" {
		return OnDeleteBlock
	}
	return f.OnDelete
}

// validateOnDelete refuses an onDelete that could not do what it says, at load
// rather than on the first delete that meets it.
func validateOnDelete(d *DocType, f *Field, e func(string, ...any)) {
	switch f.OnDelete {
	case "":
		return
	case OnDeleteBlock, OnDeleteSetNull, OnDeleteCascade:
	default:
		e("field %q: onDelete %q must be \"block\", \"setNull\" or \"cascade\"", f.Fieldname, f.OnDelete)
		return
	}
	switch {
	case f.Fieldtype != "Link" && f.Fieldtype != "Dynamic Link":
		e("field %q: onDelete is for a Link or a Dynamic Link, not a %s", f.Fieldname, f.Fieldtype)
		return
	case f.Computed || d.IsVirtual():
		e("field %q: onDelete is for a field with a stored value", f.Fieldname)
		return
	case f.OnDelete == OnDeleteBlock:
		return
	case d.IsTree && f.Fieldname == d.TreeParentField():
		// a node with children is never deleted, whatever the link says
		e("field %q: onDelete is not for a tree's parent field: a node with children is not deleted", f.Fieldname)
		return
	}
	if f.OnDelete == OnDeleteCascade {
		if d.IsChild {
			e("field %q: onDelete \"cascade\" is not for a child table, whose rows belong to their parent; use \"setNull\"", f.Fieldname)
		}
		if d.IsSingle {
			e("field %q: onDelete \"cascade\" is not for a Single, which cannot be deleted; use \"setNull\"", f.Fieldname)
		}
		return
	}
	if f.Reqd {
		e("field %q: onDelete \"setNull\" cannot empty a reqd field", f.Fieldname)
	}
	if f.Fieldtype != "Dynamic Link" {
		return
	}
	tf := d.Field(f.OptionsString())
	if tf == nil {
		return
	}
	if tf.Reqd {
		e("field %q: onDelete \"setNull\" also empties %q, which is reqd", f.Fieldname, tf.Fieldname)
	}
	for _, other := range d.Fields {
		if other != f && other.Fieldtype == "Dynamic Link" && other.OptionsString() == tf.Fieldname {
			e("field %q: onDelete \"setNull\" also empties %q, which %q reads too; give each Dynamic Link its own", f.Fieldname, tf.Fieldname, other.Fieldname)
		}
	}
}
