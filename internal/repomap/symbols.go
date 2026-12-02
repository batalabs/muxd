package repomap

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

// extractSymbols parses a file and extracts all symbols.
func (r *RepoMap) extractSymbols(path string) ([]Symbol, error) {
	ext := filepath.Ext(path)
	switch ext {
	case ".go":
		return r.extractGoSymbols(path)
	case ".py":
		return r.extractPythonSymbols(path)
	case ".js", ".ts", ".tsx":
		return r.extractJSSymbols(path)
	default:
		return nil, fmt.Errorf("unsupported extension: %s", ext)
	}
}

// extractGoSymbols extracts symbols from a Go file using go/parser.
func (r *RepoMap) extractGoSymbols(path string) ([]Symbol, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	fset := token.NewFileSet()
	node, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return nil, err
	}

	var symbols []Symbol

	for _, decl := range node.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			sym := Symbol{
				Name: d.Name.Name,
				Kind: SymbolFunction,
				Line: fset.Position(d.Pos()).Line,
			}
			if d.Recv != nil {
				sym.Kind = SymbolMethod
				sym.Receiver = receiverType(d.Recv)
			}
			sym.Signature = formatGoFuncSignature(d)
			sym.Exported = ast.IsExported(d.Name.Name)
			symbols = append(symbols, sym)

		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					kind := SymbolType
					var extra string
					switch t := s.Type.(type) {
					case *ast.StructType:
						kind = SymbolStruct
						extra = formatStructFields(t)
					case *ast.InterfaceType:
						kind = SymbolInterface
						extra = formatInterfaceMethods(t)
					}
					sig := fmt.Sprintf("type %s %s", s.Name.Name, kind)
					if extra != "" {
						sig = fmt.Sprintf("type %s %s { %s }", s.Name.Name, kind, extra)
					}
					symbols = append(symbols, Symbol{
						Name:      s.Name.Name,
						Kind:      kind,
						Signature: sig,
						Line:      fset.Position(s.Pos()).Line,
						Exported:  ast.IsExported(s.Name.Name),
					})

				case *ast.ValueSpec:
					kind := SymbolVar
					if d.Tok == token.CONST {
						kind = SymbolConst
					}
					for _, name := range s.Names {
						typeStr := ""
						if s.Type != nil {
							typeStr = " " + exprToString(s.Type)
						}
						symbols = append(symbols, Symbol{
							Name:      name.Name,
							Kind:      kind,
							Signature: fmt.Sprintf("%s %s%s", d.Tok, name.Name, typeStr),
							Line:      fset.Position(name.Pos()).Line,
							Exported:  ast.IsExported(name.Name),
						})
					}
				}
			}
		}
	}

	return symbols, nil
}

func receiverType(recv *ast.FieldList) string {
	if recv == nil || len(recv.List) == 0 {
		return ""
	}
	field := recv.List[0]
	if len(field.Names) > 0 {
		// Named receiver: (p *Type)
		if t, ok := field.Type.(*ast.StarExpr); ok {
			return fmt.Sprintf("%s *%s", field.Names[0].Name, exprToString(t.X))
		}
		return fmt.Sprintf("%s %s", field.Names[0].Name, exprToString(field.Type))
	}
	// Unnamed receiver: (*Type)
	return exprToString(field.Type)
}

func formatGoFuncSignature(fn *ast.FuncDecl) string {
	var b strings.Builder
	b.WriteString("func ")
	if fn.Recv != nil {
		b.WriteString("(")
		b.WriteString(receiverType(fn.Recv))
		b.WriteString(") ")
	}
	b.WriteString(fn.Name.Name)
	b.WriteString(fieldListToString(fn.Type.Params))
	if fn.Type.Results != nil && len(fn.Type.Results.List) > 0 {
		b.WriteString(" ")
		b.WriteString(fieldListToString(fn.Type.Results))
	}
	return b.String()
}

func fieldListToString(fl *ast.FieldList) string {
	if fl == nil {
		return "()"
	}
	var parts []string
	for _, f := range fl.List {
		typeStr := exprToString(f.Type)
		if len(f.Names) == 0 {
			parts = append(parts, typeStr)
		} else {
			for _, name := range f.Names {
				parts = append(parts, name.Name+" "+typeStr)
			}
		}
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func formatStructFields(st *ast.StructType) string {
	if st.Fields == nil || len(st.Fields.List) == 0 {
		return ""
	}
	var fields []string
	maxFields := 5
	count := 0
	for _, f := range st.Fields.List {
		if count >= maxFields {
			fields = append(fields, "...")
			break
		}
		typeStr := exprToString(f.Type)
		if len(f.Names) == 0 {
			// Embedded field
			fields = append(fields, typeStr)
		} else {
			for _, name := range f.Names {
				fields = append(fields, fmt.Sprintf("%s %s", name.Name, typeStr))
				count++
				if count >= maxFields {
					break
				}
			}
		}
	}
	return strings.Join(fields, ", ")
}

func formatInterfaceMethods(it *ast.InterfaceType) string {
	if it.Methods == nil || len(it.Methods.List) == 0 {
		return ""
	}
	var methods []string
	maxMethods := 5
	count := 0
	for _, f := range it.Methods.List {
		if count >= maxMethods {
			methods = append(methods, "...")
			break
		}
		if ft, ok := f.Type.(*ast.FuncType); ok {
			for _, name := range f.Names {
				sig := fmt.Sprintf("%s%s", name.Name, fieldListToString(ft.Params))
				if ft.Results != nil && len(ft.Results.List) > 0 {
					sig += " " + fieldListToString(ft.Results)
				}
				methods = append(methods, sig)
				count++
			}
		} else {
			// Embedded interface
			methods = append(methods, exprToString(f.Type))
			count++
		}
	}
	return strings.Join(methods, ", ")
}

func exprToString(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return "*" + exprToString(t.X)
	case *ast.ArrayType:
		if t.Len == nil {
			return "[]" + exprToString(t.Elt)
		}
		return fmt.Sprintf("[%s]%s", exprToString(t.Len), exprToString(t.Elt))
	case *ast.SelectorExpr:
		return exprToString(t.X) + "." + t.Sel.Name
	case *ast.MapType:
		return "map[" + exprToString(t.Key) + "]" + exprToString(t.Value)
	case *ast.InterfaceType:
		return "interface{}"
	case *ast.ChanType:
		switch t.Dir {
		case ast.SEND:
			return "chan<- " + exprToString(t.Value)
		case ast.RECV:
			return "<-chan " + exprToString(t.Value)
		default:
			return "chan " + exprToString(t.Value)
		}
	case *ast.FuncType:
		return "func" + fieldListToString(t.Params) + " " + fieldListToString(t.Results)
	case *ast.Ellipsis:
		return "..." + exprToString(t.Elt)
	case *ast.BasicLit:
		return t.Value
	case *ast.ParenExpr:
		return "(" + exprToString(t.X) + ")"
	case *ast.UnaryExpr:
		return t.Op.String() + exprToString(t.X)
	case *ast.BinaryExpr:
		return exprToString(t.X) + " " + t.Op.String() + " " + exprToString(t.Y)
	default:
		return "..."
	}
}

// extractPythonSymbols extracts symbols from Python files using simple parsing.
func (r *RepoMap) extractPythonSymbols(path string) ([]Symbol, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var symbols []Symbol
	lines := bytes.Split(src, []byte("\n"))

	for lineNum, line := range lines {
		lineStr := string(line)
		trimmed := strings.TrimSpace(lineStr)

		// Class definitions
		if strings.HasPrefix(trimmed, "class ") {
			parts := strings.Fields(trimmed[6:])
			if len(parts) > 0 {
				name := strings.Split(parts[0], "(")[0]
				name = strings.Split(name, ":")[0]
				symbols = append(symbols, Symbol{
					Name:      name,
					Kind:      SymbolClass,
					Signature: "class " + name,
					Line:      lineNum + 1,
				})
			}
		}

		// Function definitions
		if strings.HasPrefix(trimmed, "def ") || strings.HasPrefix(trimmed, "async def ") {
			prefix := "def "
			if strings.HasPrefix(trimmed, "async ") {
				prefix = "async def "
			}
			rest := trimmed[len(prefix):]
			if idx := strings.Index(rest, "("); idx > 0 {
				name := rest[:idx]
				// Get full signature up to colon
				sigEnd := strings.Index(rest, ":")
				if sigEnd > 0 {
					sig := prefix + rest[:sigEnd] + ")"
					symbols = append(symbols, Symbol{
						Name:      name,
						Kind:      SymbolFunction,
						Signature: sig,
						Line:      lineNum + 1,
					})
				}
			}
		}
	}

	return symbols, nil
}

// extractJSSymbols extracts symbols from JavaScript/TypeScript files.
func (r *RepoMap) extractJSSymbols(path string) ([]Symbol, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var symbols []Symbol
	lines := bytes.Split(src, []byte("\n"))

	for lineNum, line := range lines {
		lineStr := string(line)
		trimmed := strings.TrimSpace(lineStr)

		// Class definitions
		if strings.HasPrefix(trimmed, "class ") || strings.HasPrefix(trimmed, "export class ") {
			parts := strings.Fields(trimmed)
			for i, p := range parts {
				if p == "class" && i+1 < len(parts) {
					name := strings.Split(parts[i+1], " ")[0]
					name = strings.Split(name, "{")[0]
					name = strings.Split(name, "e")[0]
					symbols = append(symbols, Symbol{
						Name:      name,
						Kind:      SymbolClass,
						Signature: "class " + name,
						Line:      lineNum + 1,
					})
					break
				}
			}
		}

		// Function definitions
		if strings.HasPrefix(trimmed, "function ") || strings.HasPrefix(trimmed, "export function ") {
			parts := strings.Fields(trimmed)
			for i, p := range parts {
				if p == "function" && i+1 < len(parts) {
					name := strings.Split(parts[i+1], "(")[0]
					symbols = append(symbols, Symbol{
						Name:      name,
						Kind:      SymbolFunction,
						Signature: "function " + name + "()",
						Line:      lineNum + 1,
					})
					break
				}
			}
		}

		// Const/let/var function expressions
		if strings.HasPrefix(trimmed, "const ") || strings.HasPrefix(trimmed, "let ") || strings.HasPrefix(trimmed, "var ") {
			if strings.Contains(trimmed, "=>") || strings.Contains(trimmed, "function") {
				parts := strings.Fields(trimmed)
				if len(parts) >= 2 {
					name := strings.Split(parts[1], "=")[0]
					name = strings.TrimSpace(name)
					symbols = append(symbols, Symbol{
						Name:      name,
						Kind:      SymbolFunction,
						Signature: parts[0] + " " + name + "()",
						Line:      lineNum + 1,
					})
				}
			}
		}

		// TypeScript interface
		if strings.HasPrefix(trimmed, "interface ") || strings.HasPrefix(trimmed, "export interface ") {
			parts := strings.Fields(trimmed)
			for i, p := range parts {
				if p == "interface" && i+1 < len(parts) {
					name := strings.Split(parts[i+1], "{")[0]
					name = strings.Split(name, " ")[0]
					symbols = append(symbols, Symbol{
						Name:      name,
						Kind:      SymbolInterface,
						Signature: "interface " + name,
						Line:      lineNum + 1,
					})
					break
				}
			}
		}

		// TypeScript type
		if strings.HasPrefix(trimmed, "type ") || strings.HasPrefix(trimmed, "export type ") {
			parts := strings.Fields(trimmed)
			for i, p := range parts {
				if p == "type" && i+1 < len(parts) {
					name := strings.Split(parts[i+1], "=")[0]
					name = strings.TrimSpace(name)
					symbols = append(symbols, Symbol{
						Name:      name,
						Kind:      SymbolType,
						Signature: "type " + name,
						Line:      lineNum + 1,
					})
					break
				}
			}
		}
	}

	return symbols, nil
}
