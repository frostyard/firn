package disk

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// All commands issued by partitioning or retagging must use writePartition unless they
// only settle udev or ask the kernel to re-read the partition table. A new
// direct command cannot bypass the guard merely by using a different tool.
func TestPartitionCommandsDoNotBypassWriteGuard(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "partition.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		switch fn.Name.Name {
		case "partition":
			seen = true
		case "PartitionGrub2", "PartitionSystemdBoot", "SetPartitionType":
		default:
			continue
		}
		for n := range ast.Preorder(fn.Body) {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				continue
			}
			method, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			switch method.Sel.Name {
			case "Run", "RunInput", "RunStream":
				if method.Sel.Name == "Run" && isPartitionSyncCommand(call.Args) {
					continue
				}
				t.Errorf("%s: direct %s bypasses writePartition", fset.Position(call.Pos()), method.Sel.Name)
			}
		}
	}
	if !seen {
		t.Fatal("partition function not found")
	}
}

func isPartitionSyncCommand(args []ast.Expr) bool {
	if len(args) != 3 {
		return false
	}
	cmd, ok := args[1].(*ast.BasicLit)
	if !ok {
		return false
	}
	switch cmd.Value {
	case `"udevadm"`:
		arg, ok := args[2].(*ast.BasicLit)
		return ok && arg.Value == `"settle"`
	case `"partprobe"`:
		arg, ok := args[2].(*ast.Ident)
		return ok && arg.Name == "disk"
	default:
		return false
	}
}
