package vm

// Windows protects instances and locks with a private DACL in privateDir; other
// entries inherit the ACL of the home's parent.
func restrictHome(string) {}

func (d *Diagnostics) CheckHomePermissions(string) {}
