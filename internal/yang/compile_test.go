package yang

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lighty-go/internal/model"
)

func writeTestModels(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func loadFiles(t *testing.T, files map[string]string) *Registry {
	t.Helper()
	r := NewRegistry()
	if err := r.Load(writeTestModels(t, files)); err != nil {
		t.Fatalf("Load: %v", err)
	}
	return r
}

func loadFilesErr(t *testing.T, files map[string]string) error {
	t.Helper()
	r := NewRegistry()
	err := r.Load(writeTestModels(t, files))
	if err == nil {
		t.Fatal("Load succeeded, want error")
	}
	return err
}

func wantYangErr(t *testing.T, err error, substrs ...string) *Error {
	t.Helper()
	var ye *Error
	if !errors.As(err, &ye) {
		t.Fatalf("error %T %v is not *yang.Error", err, err)
	}
	text := ye.Error()
	for _, s := range substrs {
		if !strings.Contains(text, s) {
			t.Fatalf("error %q does not contain %q", text, s)
		}
	}
	return ye
}

func TestLoadEmbeddedModels(t *testing.T) {
	r := NewRegistry()
	if err := r.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	s := r.Schema()
	for _, name := range []string{
		"example-system", "example-augment", "example-device",
		"ietf-interfaces", "ietf-ip", "ietf-yang-library",
		"ietf-netconf", "ietf-netconf-monitoring", "ietf-restconf",
		"ietf-inet-types", "ietf-yang-types", "ietf-datastores", "iana-if-type",
	} {
		if s.Module(name) == nil {
			t.Errorf("module %q missing", name)
		}
	}
	// Module metadata and ModuleSetID formula.
	var b strings.Builder
	for _, m := range s.Modules {
		if m.Source == "" || len(m.SHA256) != 64 || m.Origin == "" {
			t.Errorf("module %s metadata incomplete: origin=%q sha=%q", m.Name, m.Origin, m.SHA256)
		}
		sum := sha256.Sum256([]byte(m.Source))
		if hex.EncodeToString(sum[:]) != m.SHA256 {
			t.Errorf("module %s sha256 mismatch", m.Name)
		}
		b.WriteString("lighty-go/v1 " + m.Name + "@" + m.Revision + "\n")
	}
	wantID := sha256.Sum256([]byte(b.String()))
	if s.ModuleSetID != hex.EncodeToString(wantID[:]) {
		t.Errorf("ModuleSetID = %s, want %s", s.ModuleSetID, hex.EncodeToString(wantID[:]))
	}
	// Features are sorted and complete.
	ifm := s.Module("ietf-interfaces")
	if ifm.YangVersion != "1.1" || len(ifm.Features) == 0 {
		t.Errorf("ietf-interfaces metadata: version=%q features=%v", ifm.YangVersion, ifm.Features)
	}
	for i := 1; i < len(ifm.Features); i++ {
		if ifm.Features[i-1] > ifm.Features[i] {
			t.Errorf("features not sorted: %v", ifm.Features)
		}
	}
	// example-system compiled structure.
	sys := s.RootData(model.QName{Module: "example-system", Name: "system"})
	if sys == nil || sys.Kind != model.SchemaContainer || !sys.Presence || !sys.Config {
		t.Fatalf("system = %+v", sys)
	}
	iface := sys.Child(model.QName{Module: "example-system", Name: "interface"})
	if iface == nil || iface.Kind != model.SchemaList || iface.MaxElements != 64 || iface.OrderedBy != model.OrderedByUser {
		t.Fatalf("interface = %+v", iface)
	}
	if len(iface.Keys) != 1 || iface.Keys[0] != (model.QName{Module: "example-system", Name: "name"}) {
		t.Fatalf("interface keys = %v", iface.Keys)
	}
	mtu := iface.Child(model.QName{Module: "example-system", Name: "mtu"})
	if mtu == nil || !mtu.HasDefault || mtu.Default != "1500" || mtu.Type.Kind != model.TypeUint16 {
		t.Fatalf("mtu = %+v", mtu)
	}
	if len(mtu.Type.Ranges) != 1 || mtu.Type.Ranges[0] != (model.Range{Min: "68", Max: "9216"}) {
		t.Fatalf("mtu ranges = %v", mtu.Type.Ranges)
	}
	typ := iface.Child(model.QName{Module: "example-system", Name: "type"})
	if typ == nil || !typ.HasDefault || typ.Default != "example-system:ethernet" {
		t.Fatalf("interface type leaf = %+v", typ)
	}
	if len(typ.Type.IdentityBases) != 1 || typ.Type.IdentityBases[0] != (model.QName{Module: "example-system", Name: "interface-type"}) {
		t.Fatalf("identityref bases = %v", typ.Type.IdentityBases)
	}
	en := iface.Child(model.QName{Module: "example-system", Name: "enabled"})
	if en == nil || en.Default != "true" || !en.HasDefault {
		t.Fatalf("enabled = %+v", en)
	}
	admin := iface.Child(model.QName{Module: "example-system", Name: "admin-state"})
	if admin == nil || admin.Default != "up" || len(admin.Type.Enums) != 3 {
		t.Fatalf("admin-state = %+v", admin)
	}
	caps := iface.Child(model.QName{Module: "example-system", Name: "capabilities"})
	if caps == nil || len(caps.Type.Bits) != 3 || caps.Type.Bits[0].Name != "autoneg" || caps.Type.Bits[2].Position != 2 {
		t.Fatalf("capabilities = %+v", caps)
	}
	addr := iface.Child(model.QName{Module: "example-system", Name: "address"})
	if addr == nil || addr.Type.Kind != model.TypeUnion || len(addr.Type.Union) != 2 {
		t.Fatalf("address union = %+v", addr)
	}
	parent := iface.Child(model.QName{Module: "example-system", Name: "parent"})
	sibling := iface.Child(model.QName{Module: "example-system", Name: "sibling-name"})
	nameLeaf := iface.Child(model.QName{Module: "example-system", Name: "name"})
	if parent == nil || sibling == nil || nameLeaf == nil {
		t.Fatalf("leafref leaves missing")
	}
	if parent.Type.Kind != model.TypeLeafRef || parent.Type.LeafRefTarget != nameLeaf {
		t.Fatalf("parent leafref target = %+v", parent.Type)
	}
	if parent.Type.LeafRefPath != "/example-system:system/example-system:interface/example-system:name" {
		t.Fatalf("parent LeafRefPath = %q", parent.Type.LeafRefPath)
	}
	if sibling.Type.Kind != model.TypeLeafRef || sibling.Type.LeafRefTarget != nameLeaf || sibling.Type.LeafRefPath != "../example-system:name" {
		t.Fatalf("sibling leafref = path %q target %v", sibling.Type.LeafRefPath, sibling.Type.LeafRefTarget)
	}
	if !parent.Type.RequireInstance || parent.Type.HasRequireInstance {
		t.Fatalf("leafref require-instance defaults: %+v", parent.Type)
	}
	payload := iface.Child(model.QName{Module: "example-system", Name: "payload"})
	if payload == nil || payload.Type.Kind != model.TypeBinary || len(payload.Type.Lengths) != 1 || payload.Type.Lengths[0].Max != "1024" {
		t.Fatalf("payload = %+v", payload)
	}
	// choice/case flattening and default/refine output.
	var ch *model.SchemaNode
	for _, n := range iface.Children {
		if n.Kind == model.SchemaChoice && n.QName == (model.QName{Module: "example-system", Name: "address-family"}) {
			ch = n
		}
	}
	if ch == nil || len(ch.Children) != 2 {
		t.Fatalf("choice address-family = %+v", ch)
	}
	if iface.Child(model.QName{Module: "example-system", Name: "address-family"}) != nil {
		t.Fatal("choice name must not be in the data ChildIndex")
	}
	if got := iface.Child(model.QName{Module: "example-system", Name: "ipv4-address"}); got == nil || got.Kind != model.SchemaLeaf {
		t.Fatalf("choice leaf not in ChildIndex: %v", got)
	}
	if got := iface.Child(model.QName{Module: "example-system", Name: "dns-server"}); got != nil {
		t.Fatalf("dns-server mistakenly a child of interface: %v", got)
	}
	// Relative and cross-module augments.
	desc := iface.Child(model.QName{Module: "example-system", Name: "description"})
	if desc == nil || desc.Parent != iface {
		t.Fatalf("relative augment description = %+v", desc)
	}
	qosPolicy := iface.Child(model.QName{Module: "example-augment", Name: "qos-policy"})
	if qosPolicy == nil || qosPolicy.Parent != iface || qosPolicy.Config != true {
		t.Fatalf("absolute augment qos-policy = %+v", qosPolicy)
	}
	// RPC/payload schema.
	rpc := s.RPC(model.QName{Module: "example-system", Name: "reset-interface"})
	if rpc == nil || rpc.Kind != model.SchemaRPC || rpc.Input() == nil || rpc.Output() == nil {
		t.Fatalf("reset-interface rpc = %+v", rpc)
	}
	inLeaf := rpc.Input().Child(model.QName{Module: "example-system", Name: "name"})
	if inLeaf == nil || inLeaf.Type.LeafRefTarget != nameLeaf {
		t.Fatalf("rpc input leafref = %+v", inLeaf)
	}
	if got := rpc.Child(model.QName{Module: "example-system", Name: "name"}); got != inLeaf {
		t.Fatalf("rpc.ChildIndex does not mirror input parameters")
	}
	notif := s.Notification(model.QName{Module: "example-system", Name: "interface-state-change"})
	if notif == nil || notif.Kind != model.SchemaNotification || notif.Child(model.QName{Module: "example-system", Name: "admin-state"}) == nil {
		t.Fatalf("notification = %+v", notif)
	}
	// Standard model augment (ietf-ip into ietf-interfaces).
	ifaces := s.RootData(model.QName{Module: "ietf-interfaces", Name: "interfaces"})
	ii := ifaces.Child(model.QName{Module: "ietf-interfaces", Name: "interface"})
	ipv4 := ii.Child(model.QName{Module: "ietf-ip", Name: "ipv4"})
	if ipv4 == nil || ipv4.Kind != model.SchemaContainer || ipv4.Parent != ii || !ipv4.Config {
		t.Fatalf("ietf-ip ipv4 augment = %+v", ipv4)
	}
	if len(ipv4.Children) == 0 || ipv4.Child(model.QName{Module: "ietf-ip", Name: "address"}) == nil {
		t.Fatalf("ipv4 children = %d", len(ipv4.Children))
	}
	istate := s.RootData(model.QName{Module: "ietf-interfaces", Name: "interfaces-state"})
	isIface := istate.Child(model.QName{Module: "ietf-interfaces", Name: "interface"})
	ipv4State := isIface.Child(model.QName{Module: "ietf-ip", Name: "ipv4"})
	if ipv4State == nil || ipv4State.Config {
		t.Fatalf("state augment ipv4 = %+v", ipv4State)
	}
	// Identities across modules.
	q := model.QName{Module: "iana-if-type", Name: "ethernetCsmacd"}
	base := model.QName{Module: "ietf-interfaces", Name: "interface-type"}
	if s.Identity(q) == nil || !s.DerivesFrom(q, base) {
		t.Fatalf("iana-if-type identity derivation failed")
	}
	if s.DerivesFrom(model.QName{Module: "nope", Name: "x"}, base) {
		t.Fatal("DerivesFrom unknown identity returned true")
	}
	// Features.
	if len(s.Module("ietf-netconf").Features) == 0 {
		t.Fatal("ietf-netconf features missing")
	}
	// Extensions are stored, not executed.
	ext := r.Extension(model.QName{Module: "ietf-restconf", Name: "yang-data"})
	if ext == nil || !ext.HasArgument || ext.Argument != "name" || !ext.YinElement {
		t.Fatalf("ietf-restconf:yang-data extension = %+v", ext)
	}
	if r.Extension(model.QName{Module: "ietf-restconf", Name: "restconf"}) != nil {
		t.Fatal("extended container leaked into schema data")
	}
	if s.RootData(model.QName{Module: "ietf-restconf", Name: "restconf"}) != nil {
		t.Fatal("yang-data template container should not be compiled into data")
	}
	// Invariants across the whole compiled schema.
	var checkNode func(n *model.SchemaNode)
	checkNode = func(n *model.SchemaNode) {
		if n == nil {
			return
		}
		if n.Kind == model.SchemaLeaf || n.Kind == model.SchemaLeafList {
			if n.Type == nil {
				t.Errorf("%s: nil Type", n.QName)
			} else {
				if n.Type.Kind == model.TypeLeafRef && n.Type.LeafRefTarget == nil {
					t.Errorf("%s: unresolved LeafRefTarget", n.QName)
				}
				for _, p := range n.Type.Patterns {
					if p.Re == nil || !strings.HasPrefix(p.Expr, "^(?:") {
						t.Errorf("%s: pattern not precompiled/anchored: %+v", n.QName, p)
					}
				}
				if n.Type.Kind == model.TypeDecimal64 && (n.Type.FractionDigits < 1 || n.Type.FractionDigits > 18) {
					t.Errorf("%s: bad fraction-digits %d", n.QName, n.Type.FractionDigits)
				}
				if n.Type.Kind == model.TypeIdentityRef && len(n.Type.IdentityBases) == 0 {
					t.Errorf("%s: identityref without base", n.QName)
				}
				if n.Type.Kind == model.TypeUnion && len(n.Type.Union) == 0 {
					t.Errorf("%s: empty union", n.QName)
				}
				for _, r := range n.Type.Ranges {
					if r.Min == "min" || r.Max == "max" || r.Min == "MAX" || r.Max == "MIN" {
						t.Errorf("%s: unnormalized range bound %+v", n.QName, r)
					}
				}
			}
		}
		if n.Kind == model.SchemaRPC || n.Kind == model.SchemaAction {
			if in := n.Input(); in != nil && n.ChildIndex == nil {
				t.Errorf("%s: rpc ChildIndex nil with input", n.QName)
			}
		}
		for _, ch := range n.Children {
			checkNode(ch)
		}
		for _, a := range n.Actions {
			checkNode(a)
		}
		for _, nf := range n.Notifications {
			checkNode(nf)
		}
	}
	for _, n := range s.Data {
		checkNode(n)
	}
	for _, n := range s.RPCs {
		checkNode(n)
	}
	for _, n := range s.Notifications {
		checkNode(n)
	}
}

func TestRevisionSelection(t *testing.T) {
	prefixFor := func(name string) string {
		if len(name) > 8 {
			return name[:8]
		}
		return name
	}
	mod := func(name, rev string, extra string) string {
		return "module " + name + " {\n" +
			"  yang-version 1.1;\n" +
			"  namespace \"urn:test:" + name + "\";\n" +
			"  prefix " + prefixFor(name) + ";\n" +
			"  revision " + rev + " {}\n" + extra + "}\n"
	}
	// Latest revision selected when no pin.
	files := map[string]string{
		"testm@2020-01-01.yang": mod("testm", "2020-01-01", "  leaf old { type string; }\n"),
		"testm@2021-01-01.yang": mod("testm", "2021-01-01", "  leaf newer { type string; }\n"),
		"userm@2022-01-01.yang": "module userm {\n  yang-version 1.1;\n  namespace \"urn:test:userm\";\n  prefix um;\n" +
			"  import testm { prefix tm; }\n  revision 2022-01-01 {}\n  leaf u { type tm:newer; }\n}\n",
	}
	// leaf tm:newer is not a valid type name (newer is a leaf), so make importer
	// use no type references.
	files["userm@2022-01-01.yang"] = "module userm {\n  yang-version 1.1;\n  namespace \"urn:test:userm\";\n  prefix um;\n" +
		"  import testm { prefix tm; }\n  revision 2022-01-01 {}\n  leaf u { type string; }\n}\n"
	r := loadFiles(t, files)
	s := r.Schema()
	if got := s.Module("testm").Revision; got != "2021-01-01" {
		t.Fatalf("latest revision = %q", got)
	}
	if s.RootData(model.QName{Module: "testm", Name: "old"}) != nil {
		t.Fatal("unselected revision compiled")
	}
	if s.RootData(model.QName{Module: "testm", Name: "newer"}) == nil {
		t.Fatal("selected revision missing")
	}

	// Explicit revision-date pin selects the older revision.
	files["userm@2022-01-01.yang"] = "module userm {\n  yang-version 1.1;\n  namespace \"urn:test:userm\";\n  prefix um;\n" +
		"  import testm { prefix tm; revision-date 2020-01-01; }\n  revision 2022-01-01 {}\n  leaf u { type string; }\n}\n"
	r = loadFiles(t, files)
	s = r.Schema()
	if got := s.Module("testm").Revision; got != "2020-01-01" {
		t.Fatalf("pinned revision = %q", got)
	}
	if s.RootData(model.QName{Module: "testm", Name: "newer"}) != nil || s.RootData(model.QName{Module: "testm", Name: "old"}) == nil {
		t.Fatal("pinned revision content mismatch")
	}

	// Unselected revision's semantic errors are ignored.
	files["testm@2020-01-01.yang"] = mod("testm", "2020-01-01", "  augment \"/nope:nope\" {}\n")
	files["userm@2022-01-01.yang"] = "module userm {\n  yang-version 1.1;\n  namespace \"urn:test:userm\";\n  prefix um;\n" +
		"  import testm { prefix tm; }\n  revision 2022-01-01 {}\n}\n"
	r = loadFiles(t, files)
	if got := r.Schema().Module("testm").Revision; got != "2021-01-01" {
		t.Fatalf("ignored old revision not selected: %q", got)
	}

	// Conflicting pins fail listing importers.
	files["pinnera@2022-01-01.yang"] = "module pinnera {\n  yang-version 1.1;\n  namespace \"urn:test:pinnera\";\n  prefix pa;\n" +
		"  import testm { prefix tm; revision-date 2020-01-01; }\n  revision 2022-01-01 {}\n}\n"
	files["pinnerb@2022-01-01.yang"] = "module pinnerb {\n  yang-version 1.1;\n  namespace \"urn:test:pinnerb\";\n  prefix pb;\n" +
		"  import testm { prefix tm; revision-date 2021-01-01; }\n  revision 2022-01-01 {}\n}\n"
	files["testm@2020-01-01.yang"] = mod("testm", "2020-01-01", "")
	err := loadFilesErr(t, files)
	ye := wantYangErr(t, err, "conflicting revision-date pins", "testm", "pinnera", "pinnerb")
	if ye.Line == 0 {
		t.Fatalf("conflict error lacks line: %v", ye)
	}

	// Missing pinned revision.
	delete(files, "pinnerb@2022-01-01.yang")
	files["pinnera@2022-01-01.yang"] = "module pinnera {\n  yang-version 1.1;\n  namespace \"urn:test:pinnera\";\n  prefix pa;\n" +
		"  import testm { prefix tm; revision-date 1999-01-01; }\n  revision 2022-01-01 {}\n}\n"
	err = loadFilesErr(t, files)
	wantYangErr(t, err, "revision", "1999-01-01", "testm")

	// Missing import.
	err = loadFilesErr(t, map[string]string{
		"missingimp.yang": "module missingimp {\n  yang-version 1.1;\n  namespace \"urn:test:mi\";\n  prefix mi;\n  import no-such-module { prefix ns; }\n}\n",
	})
	wantYangErr(t, err, "no-such-module", "missingimp")

	// Import cycle.
	err = loadFilesErr(t, map[string]string{
		"cyc1.yang": "module cyc1 {\n  yang-version 1.1;\n  namespace \"urn:test:cyc1\";\n  prefix c1;\n  import cyc2 { prefix c2; }\n}\n",
		"cyc2.yang": "module cyc2 {\n  yang-version 1.1;\n  namespace \"urn:test:cyc2\";\n  prefix c2;\n  import cyc1 { prefix c1; }\n}\n",
	})
	wantYangErr(t, err, "import cycle", "cyc1", "cyc2")

	// Duplicate (name,revision) directory files list both paths.
	err = loadFilesErr(t, map[string]string{
		"dup1.yang": "module dupmod {\n  yang-version 1.1;\n  namespace \"urn:test:d\";\n  prefix d;\n  revision 2020-01-01 {}\n}\n",
		"dup2.yang": "module dupmod {\n  yang-version 1.1;\n  namespace \"urn:test:d\";\n  prefix d;\n  revision 2020-01-01 {}\n}\n",
	})
	wantYangErr(t, err, "duplicate", "dupmod", "dup1.yang", "dup2.yang")
}

func TestDirOverridesEmbedded(t *testing.T) {
	override := "module example-device {\n  yang-version 1.1;\n  namespace \"urn:override\";\n  prefix ov;\n" +
		"  revision 2026-12-25 {}\n  container override-marker {\n    leaf v { type string; }\n  }\n}\n"
	r := NewRegistry()
	dir := writeTestModels(t, map[string]string{"example-device@2026-12-25.yang": override})
	if err := r.Load(dir); err != nil {
		t.Fatalf("Load: %v", err)
	}
	s := r.Schema()
	if got := s.Module("example-device").Namespace; got != "urn:override" {
		t.Fatalf("override namespace = %q", got)
	}
	if s.RootData(model.QName{Module: "example-device", Name: "override-marker"}) == nil {
		t.Fatal("override module content missing")
	}
	if s.RootData(model.QName{Module: "example-device", Name: "devices"}) != nil {
		t.Fatal("embedded module content still present after override")
	}
	if !strings.HasPrefix(s.Module("example-device").Origin, dir) {
		t.Fatalf("origin = %q, want path under %q", s.Module("example-device").Origin, dir)
	}
}

func TestSubmoduleInclude(t *testing.T) {
	files := map[string]string{
		"submain@2026-01-01.yang": `module submain {
  yang-version 1.1;
  namespace "urn:test:submain";
  prefix sm;
  include suba;
  revision 2026-01-01 {}
  container root {
    uses sg;
    leaf t { type st; default 3; }
    leaf id { type identityref { base si; } default si-one; }
  }
}`,
		"suba@2026-01-01.yang": `submodule suba {
  yang-version 1.1;
  belongs-to submain { prefix sm; }
  include subb;
  typedef st {
    type uint16 { range "1..10"; }
    units "units";
  }
  grouping sg {
    leaf g { type st; }
  }
  identity si;
}`,
		"subb@2026-01-01.yang": `submodule subb {
  yang-version 1.1;
  belongs-to submain { prefix sm; }
  identity si-one { base si; }
}`,
	}
	r := loadFiles(t, files)
	s := r.Schema()
	mod := s.Module("submain")
	if mod == nil || len(mod.Includes) != 1 || mod.Includes[0] != "suba" {
		t.Fatalf("submain module = %+v", mod)
	}
	root := s.RootData(model.QName{Module: "submain", Name: "root"})
	if root == nil {
		t.Fatal("submodule grouping/data not compiled into module")
	}
	g := root.Child(model.QName{Module: "submain", Name: "g"})
	if g == nil || g.Type.Kind != model.TypeUint16 || len(g.Type.Ranges) != 1 || g.Type.Ranges[0].Max != "10" {
		t.Fatalf("grouping leaf g = %+v", g)
	}
	tleaf := root.Child(model.QName{Module: "submain", Name: "t"})
	if tleaf == nil || tleaf.Default != "3" || tleaf.Units != "units" {
		t.Fatalf("typedef leaf t = %+v", tleaf)
	}
	idleaf := root.Child(model.QName{Module: "submain", Name: "id"})
	if idleaf == nil || idleaf.Default != "submain:si-one" {
		t.Fatalf("identityref leaf id = %+v", idleaf)
	}
	if s.Identity(model.QName{Module: "submain", Name: "si-one"}) == nil {
		t.Fatal("identity from transitive submodule missing")
	}

	// Wrong belongs-to fails.
	err := loadFilesErr(t, map[string]string{
		"msub.yang": "module msub { yang-version 1.1; namespace \"urn:test:msub\"; prefix ms; include subx; }\n",
		"subx.yang": "submodule subx { yang-version 1.1; belongs-to other { prefix o; } }\n",
	})
	wantYangErr(t, err, "belongs to", "subx")
	err = loadFilesErr(t, map[string]string{
		"msub.yang": "module msub { yang-version 1.1; namespace \"urn:test:msub\"; prefix ms; include nosub; }\n",
	})
	wantYangErr(t, err, "nosub", "not found")
}

func TestGroupingUsesRefine(t *testing.T) {
	files := map[string]string{
		"gmod.yang": `module gmod {
  yang-version 1.1;
  namespace "urn:test:gmod";
  prefix gm;
  typedef baseport {
    type uint16 { range "1..100"; }
    units "ports";
    default 10;
  }
  grouping inner {
    leaf in { type string; }
  }
  grouping outer {
    uses inner;
    leaf a { type baseport; }
    container box {
      presence "box";
      leaf b { type boolean; default true; }
    }
  }
  container top {
    uses outer {
      refine a { default 20; }
      refine box { presence "refined box"; }
    }
  }
  container cfgroot {
    uses cfg {
      refine c { config false; }
    }
  }
  grouping cfg {
    container c {
      leaf x { type string; }
      leaf y { type uint8; }
    }
  }
}`,
	}
	r := loadFiles(t, files)
	s := r.Schema()
	top := s.RootData(model.QName{Module: "gmod", Name: "top"})
	if top == nil {
		t.Fatal("top missing")
	}
	if top.Child(model.QName{Module: "gmod", Name: "inner"}) != nil || top.Child(model.QName{Module: "gmod", Name: "outer"}) != nil {
		t.Fatal("grouping name leaked as data node")
	}
	for _, n := range []string{"in", "a", "box"} {
		if top.Child(model.QName{Module: "gmod", Name: n}) == nil {
			t.Fatalf("expanded node %q missing; children=%v", n, namesOf(top.Children))
		}
	}
	a := top.Child(model.QName{Module: "gmod", Name: "a"})
	if a.Default != "20" || !a.HasDefault || a.Units != "ports" || len(a.Type.Ranges) != 1 {
		t.Fatalf("refined leaf a = %+v", a)
	}
	box := top.Child(model.QName{Module: "gmod", Name: "box"})
	if box == nil || !box.Presence {
		t.Fatalf("refined box = %+v", box)
	}
	b := box.Child(model.QName{Module: "gmod", Name: "b"})
	if b == nil || b.Default != "true" {
		t.Fatalf("box.b = %+v", b)
	}
	cfgroot := s.RootData(model.QName{Module: "gmod", Name: "cfgroot"})
	c := cfgroot.Child(model.QName{Module: "gmod", Name: "c"})
	if c == nil || c.Config {
		t.Fatalf("refined config false container = %+v", c)
	}
	if x := c.Child(model.QName{Module: "gmod", Name: "x"}); x == nil || x.Config {
		t.Fatalf("config not propagated to child: %+v", x)
	}
}

func namesOf(nodes []*model.SchemaNode) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.QName.String()
	}
	return out
}

func TestTypeCompilation(t *testing.T) {
	files := map[string]string{
		"typesmod.yang": `module typesmod {
  yang-version 1.1;
  namespace "urn:test:types";
  prefix tm;
  identity base-id;
  identity derived { base base-id; }
  typedef tstr {
    type string {
      length "2..8";
      pattern '[a-z]+';
      pattern '[0-9]+' { modifier invert-match; }
    }
    default "ab";
    units "chars";
  }
  typedef tdec {
    type decimal64 {
      fraction-digits 2;
      range "-10.50..20.00 | 30.00";
    }
  }
  typedef tint {
    type int16 { range "-10..10 | 20..max"; }
  }
  typedef tuint { type uint8 { range "1..10"; } }
  typedef tbits {
    type bits {
      bit a;
      bit b { position 5; }
      bit c;
    }
  }
  typedef tenum {
    type enumeration {
      enum zero;
      enum five { value 5; }
      enum six;
    }
  }
  typedef tid { type identityref { base base-id; } }
  typedef tunion { type union { type uint16; type string { length "1..3"; } type tid; } }
  typedef tleaf { type leafref { path "../no"; } }
  container c {
    leaf s { type tstr; }
    leaf d { type tdec; default "1.5"; }
    leaf i { type tint; }
    leaf u { type tuint; }
    leaf b { type tbits; }
    leaf e { type tenum; }
    leaf id { type tid; default derived; }
    leaf un { type tunion; default "42"; }
    leaf no { type string; }
    leaf lr { type tleaf; }
  }
}`,
	}
	r := loadFiles(t, files)
	s := r.Schema()
	c := s.RootData(model.QName{Module: "typesmod", Name: "c"})
	leaf := func(name string) *model.SchemaNode {
		n := c.Child(model.QName{Module: "typesmod", Name: name})
		if n == nil {
			t.Fatalf("leaf %s missing", name)
		}
		return n
	}
	str := leaf("s")
	if str.Default != "ab" || !str.HasDefault || str.Units != "chars" {
		t.Fatalf("s default/units = %+v", str)
	}
	if len(str.Type.Lengths) != 1 || str.Type.Lengths[0].Min != "2" || str.Type.Lengths[0].Max != "8" {
		t.Fatalf("s lengths = %v", str.Type.Lengths)
	}
	if len(str.Type.Patterns) != 2 || str.Type.Patterns[0].Re == nil || str.Type.Patterns[0].Inverted ||
		str.Type.Patterns[1].Re == nil || !str.Type.Patterns[1].Inverted {
		t.Fatalf("s patterns = %+v", str.Type.Patterns)
	}
	dec := leaf("d")
	if dec.Default != "1.50" || dec.Type.FractionDigits != 2 {
		t.Fatalf("d = %+v", dec)
	}
	if len(dec.Type.Ranges) != 2 || dec.Type.Ranges[0] != (model.Range{Min: "-10.50", Max: "20.00"}) || dec.Type.Ranges[1] != (model.Range{Min: "30.00", Max: "30.00"}) {
		t.Fatalf("decimal ranges = %v", dec.Type.Ranges)
	}
	i := leaf("i")
	if len(i.Type.Ranges) != 2 || i.Type.Ranges[0] != (model.Range{Min: "-10", Max: "10"}) || i.Type.Ranges[1] != (model.Range{Min: "20", Max: "32767"}) {
		t.Fatalf("int ranges = %v", i.Type.Ranges)
	}
	b := leaf("b")
	if len(b.Type.Bits) != 3 || b.Type.Bits[0].Name != "a" || b.Type.Bits[1].Name != "b" || b.Type.Bits[1].Position != 5 || b.Type.Bits[2].Name != "c" || b.Type.Bits[2].Position != 6 {
		t.Fatalf("bits = %+v", b.Type.Bits)
	}
	e := leaf("e")
	if len(e.Type.Enums) != 3 || e.Type.Enums[0].Value != 0 || e.Type.Enums[1].Value != 5 || e.Type.Enums[2].Value != 6 || e.Type.Enums[2].Name != "six" {
		t.Fatalf("enums = %+v", e.Type.Enums)
	}
	id := leaf("id")
	if id.Default != "typesmod:derived" || len(id.Type.IdentityBases) != 1 || id.Type.IdentityBases[0] != (model.QName{Module: "typesmod", Name: "base-id"}) {
		t.Fatalf("identityref = %+v", id)
	}
	un := leaf("un")
	if un.Default != "42" || un.Type.Kind != model.TypeUnion || len(un.Type.Union) != 3 {
		t.Fatalf("union = %+v", un)
	}
	lr := leaf("lr")
	no := leaf("no")
	if lr.Type.LeafRefTarget != no || lr.Type.LeafRefPath != "../typesmod:no" {
		t.Fatalf("typedef leafref = path %q target %v", lr.Type.LeafRefPath, lr.Type.LeafRefTarget)
	}

	// Imported prefix and identity default resolution.
	files2 := map[string]string{
		"importdef.yang": `module importdef {
  yang-version 1.1;
  namespace "urn:test:importdef";
  prefix im;
  import example-system { prefix exsys; }
  identity localeth { base exsys:interface-type; }
  container box {
    leaf kind { type identityref { base exsys:interface-type; } default exsys:ethernet; }
    leaf kind2 { type identityref { base exsys:interface-type; } default localeth; }
  }
}`,
	}
	r2 := loadFiles(t, files2)
	box := r2.Schema().RootData(model.QName{Module: "importdef", Name: "box"})
	k1 := box.Child(model.QName{Module: "importdef", Name: "kind"})
	k2 := box.Child(model.QName{Module: "importdef", Name: "kind2"})
	if k1 == nil || k1.Default != "example-system:ethernet" {
		t.Fatalf("import prefix default = %+v", k1)
	}
	if k2 == nil || k2.Default != "importdef:localeth" {
		t.Fatalf("unprefixed own-module default = %+v", k2)
	}
}

func TestIdentityrefDefaultUnprefixedOwnModule(t *testing.T) {
	files := map[string]string{
		"owndef.yang": `module owndef {
  yang-version 1.1;
  namespace "urn:test:owndef";
  prefix od;
  import example-system { prefix exsys; }
  identity local {}
  container box {
    leaf k { type identityref { base exsys:interface-type; } default exsys:ethernet; }
  }
}`,
	}
	r := loadFiles(t, files)
	box := r.Schema().RootData(model.QName{Module: "owndef", Name: "box"})
	if k := box.Child(model.QName{Module: "owndef", Name: "k"}); k == nil || k.Default != "example-system:ethernet" {
		t.Fatalf("imported identityref default = %+v", k)
	}
}

func TestCompileErrors(t *testing.T) {
	cases := []struct {
		name string
		file string
		src  string
		want []string
		path string
	}{
		{
			name: "range relaxation",
			file: "badrange.yang",
			src: `module badrange {
  yang-version 1.1; namespace "urn:test:br"; prefix br;
  typedef tp { type uint8 { range "1..10"; } }
  typedef tq { type tp { range "1..20"; } }
  leaf x { type tq; }
}`,
			want: []string{"not a subset", "badrange.yang:"},
		},
		{
			name: "length relaxation",
			file: "badlen.yang",
			src: `module badlen {
  yang-version 1.1; namespace "urn:test:bl"; prefix bl;
  typedef ta { type string { length "1..5"; } }
  typedef tb { type ta { length "1..9"; } }
  leaf x { type tb; }
}`,
			want: []string{"not a subset", "badlen.yang:"},
		},
		{
			name: "bad pattern",
			file: "badpat.yang",
			src: `module badpat {
  yang-version 1.1; namespace "urn:test:bp"; prefix bp;
  leaf x { type string { pattern "[a-"; } }
}`,
			want: []string{"invalid pattern", "badpat.yang:"},
		},
		{
			name: "decimal missing fraction digits",
			file: "badfd.yang",
			src: `module badfd {
  yang-version 1.1; namespace "urn:test:bf"; prefix bf;
  leaf x { type decimal64; }
}`,
			want: []string{"fraction-digits", "badfd.yang:"},
		},
		{
			name: "unknown typedef",
			file: "badtd.yang",
			src: `module badtd {
  yang-version 1.1; namespace "urn:test:bt"; prefix bt;
  leaf x { type nope; }
}`,
			want: []string{"unknown typedef", "badtd.yang:"},
		},
		{
			name: "typedef cycle",
			file: "tdcyc.yang",
			src: `module tdcyc {
  yang-version 1.1; namespace "urn:test:tc"; prefix tc;
  typedef a { type b; }
  typedef b { type a; }
  leaf x { type a; }
}`,
			want: []string{"cyclic typedef", "tdcyc.yang:"},
		},
		{
			name: "unknown identity base",
			file: "badid.yang",
			src: `module badid {
  yang-version 1.1; namespace "urn:test:bi"; prefix bi;
  identity x { base missing-base; }
}`,
			want: []string{"unknown base identity", "badid.yang:"},
		},
		{
			name: "identity cycle",
			file: "idcyc.yang",
			src: `module idcyc {
  yang-version 1.1; namespace "urn:test:ic"; prefix ic;
  identity a { base b; }
  identity b { base a; }
}`,
			want: []string{"cycle", "idcyc.yang:"},
		},
		{
			name: "dangling leafref",
			file: "badlr.yang",
			src: `module badlr {
  yang-version 1.1; namespace "urn:test:blr"; prefix blr;
  container c {
    leaf r { type leafref { path "/blr:c/blr:missing"; } }
  }
}`,
			want: []string{"leafref", "missing", "badlr.yang:", "/badlr:c/badlr:r"},
			path: "/badlr:c/badlr:r",
		},
		{
			name: "leafref target not leaf",
			file: "badlrt.yang",
			src: `module badlrt {
  yang-version 1.1; namespace "urn:test:blt"; prefix blt;
  container c {
    leaf r { type leafref { path "/blt:c"; } }
  }
}`,
			want: []string{"not a leaf or leaf-list", "badlrt.yang:"},
		},
		{
			name: "leafref predicate key invalid",
			file: "badlrp.yang",
			src: `module badlrp {
  yang-version 1.1; namespace "urn:test:blp"; prefix blp;
  list l {
    key "k";
    leaf k { type string; }
    leaf z { type string; }
  }
  leaf r { type leafref { path "/blp:l[blp:z='x']/blp:k"; } }
}`,
			want: []string{"not a key", "badlrp.yang:"},
		},
		{
			name: "leafref literal invalid",
			file: "badlrl.yang",
			src: `module badlrl {
  yang-version 1.1; namespace "urn:test:bll"; prefix bll;
  list l {
    key "k";
    leaf k { type uint8; }
  }
  leaf r { type leafref { path "/bll:l[bll:k='abc']/bll:k"; } }
}`,
			want: []string{"literal", "invalid", "badlrl.yang:"},
		},
		{
			name: "leafref cycle",
			file: "lrcyc.yang",
			src: `module lrcyc {
  yang-version 1.1; namespace "urn:test:lrc"; prefix lrc;
  container c {
    leaf a { type leafref { path "../lrc:b"; } }
    leaf b { type leafref { path "../lrc:a"; } }
  }
}`,
			want: []string{"cycle", "lrcyc.yang:"},
		},
		{
			name: "missing key leaf",
			file: "badkey.yang",
			src: `module badkey {
  yang-version 1.1; namespace "urn:test:bk"; prefix bk;
  list l { key "nope"; leaf k { type string; } }
}`,
			want: []string{"key leaf", "nope", "badkey.yang:"},
		},
		{
			name: "key not leaf",
			file: "badkey2.yang",
			src: `module badkey2 {
  yang-version 1.1; namespace "urn:test:bk2"; prefix bk2;
  list l { key "c"; container c { leaf x { type string; } } }
}`,
			want: []string{"not a leaf", "badkey2.yang:"},
		},
		{
			name: "keyless config list",
			file: "keyless.yang",
			src: `module keyless {
  yang-version 1.1; namespace "urn:test:kl"; prefix kl;
  list l { leaf k { type string; } }
}`,
			want: []string{"requires a key", "keyless.yang:"},
		},
		{
			name: "unique missing leaf",
			file: "baduniq.yang",
			src: `module baduniq {
  yang-version 1.1; namespace "urn:test:bu"; prefix bu;
  list l { key "k"; unique "nope"; leaf k { type string; } }
}`,
			want: []string{"unique", "nope", "baduniq.yang:"},
		},
		{
			name: "mandatory with default",
			file: "manddef.yang",
			src: `module manddef {
  yang-version 1.1; namespace "urn:test:md"; prefix md;
  leaf x { type string; mandatory true; default "a"; }
}`,
			want: []string{"mandatory", "default", "manddef.yang:"},
		},
		{
			name: "leaf-list default min elements",
			file: "lldef.yang",
			src: `module lldef {
  yang-version 1.1; namespace "urn:test:ld"; prefix ld;
  leaf-list x { type string; default "a"; min-elements 1; }
}`,
			want: []string{"min-elements", "default", "lldef.yang:"},
		},
		{
			name: "choice mandatory default",
			file: "chdef.yang",
			src: `module chdef {
  yang-version 1.1; namespace "urn:test:cd"; prefix cd;
  choice c { mandatory true; default k; case k { leaf a { type string; } } }
}`,
			want: []string{"mandatory choice", "default", "chdef.yang:"},
		},
		{
			name: "choice duplicate case name",
			file: "chdup.yang",
			src: `module chdup {
  yang-version 1.1; namespace "urn:test:chd"; prefix chd;
  choice c { case k { leaf a { type string; } } case k { leaf b { type string; } } }
}`,
			want: []string{"duplicate case", "chdup.yang:"},
		},
		{
			name: "choice ambiguous qname",
			file: "chamb.yang",
			src: `module chamb {
  yang-version 1.1; namespace "urn:test:cha"; prefix cha;
  container p {
    choice c {
      case a { leaf same { type string; } }
      case b { leaf same { type string; } }
    }
  }
}`,
			want: []string{"duplicate node", "same", "chamb.yang:"},
		},
		{
			name: "dangling augment",
			file: "badag.yang",
			src: `module badag {
  yang-version 1.1; namespace "urn:test:ba"; prefix ba;
  augment "/ba:missing" { leaf x { type string; } }
}`,
			want: []string{"augment", "missing", "badag.yang:"},
		},
		{
			name: "augment target leaf",
			file: "badag2.yang",
			src: `module badag2 {
  yang-version 1.1; namespace "urn:test:ba2"; prefix ba2;
  leaf x { type string; }
  augment "/ba2:x" { leaf y { type string; } }
}`,
			want: []string{"cannot be augmented", "badag2.yang:"},
		},
		{
			name: "top-level relative augment",
			file: "badag3.yang",
			src: `module badag3 {
  yang-version 1.1; namespace "urn:test:ba3"; prefix ba3;
  augment "x" { leaf y { type string; } }
}`,
			want: []string{"must be absolute", "badag3.yang:"},
		},
		{
			name: "unknown statement",
			file: "unk.yang",
			src: `module unk {
  yang-version 1.1; namespace "urn:test:u"; prefix u;
  container c { frobnicate x; }
}`,
			want: []string{"unexpected statement", "frobnicate", "unk.yang:"},
		},
		{
			name: "unknown prefix in type",
			file: "badpfx.yang",
			src: `module badpfx {
  yang-version 1.1; namespace "urn:test:bp2"; prefix bp2;
  leaf x { type nope:foo; }
}`,
			want: []string{"unknown prefix", "nope", "badpfx.yang:"},
		},
		{
			name: "module missing namespace",
			file: "nons.yang",
			src:  `module nons { prefix ns; }`,
			want: []string{"requires a namespace", "nons.yang"},
		},
		{
			name: "module missing prefix",
			file: "nopfx.yang",
			src:  `module nopfx { namespace "urn:test:np"; }`,
			want: []string{"requires a valid prefix", "nopfx.yang"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := loadFilesErr(t, map[string]string{tc.file: tc.src})
			ye := wantYangErr(t, err, tc.want...)
			if ye.Line == 0 {
				t.Fatalf("error has no line: %v", ye)
			}
			if tc.path != "" && ye.Path != tc.path {
				t.Fatalf("error path = %q, want %q (%v)", ye.Path, tc.path, ye)
			}
			if ye.Origin == "" || !strings.Contains(ye.Error(), tc.file) {
				t.Fatalf("error missing origin %q: %v", tc.file, ye)
			}
		})
	}
}

func TestYANG10Rejects11Statements(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"action", "container c { action a { input { leaf x { type string; } } } }", "action requires YANG 1.1"},
		{"anydata", "anydata d;", "anydata requires YANG 1.1"},
		{"leaf-list default", "leaf-list ll { type string; default \"a\"; }", "leaf-list default requires YANG 1.1"},
		{"leafref require-instance", "leaf x { type leafref { path \"/x\"; require-instance false; } }", "require-instance requires YANG 1.1"},
		{"modifier", "leaf x { type string { pattern \"a\" { modifier invert-match; } } }", "pattern modifier requires YANG 1.1"},
		{"multiple identityref base", "identity b1; identity b2; leaf x { type identityref { base b1; base b2; } }", "multiple base"},
		{"nested notification", "container c { notification n { leaf x { type string; } } }", "nested notification requires YANG 1.1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "module v10_" + strings.ReplaceAll(tc.name, " ", "_") + " {\n  yang-version 1;\n  namespace \"urn:test:v10\";\n  prefix v10;\n  " + tc.body + "\n}\n"
			err := loadFilesErr(t, map[string]string{"v10.yang": src})
			wantYangErr(t, err, tc.want, "v10.yang:")
		})
	}
	// Config false keyless lists are allowed.
	r := loadFiles(t, map[string]string{
		"keylessok.yang": `module keylessok {
  yang-version 1.1; namespace "urn:test:klok"; prefix klok;
  list state {
    config false;
    leaf v { type string; }
  }
}`,
	})
	l := r.Schema().RootData(model.QName{Module: "keylessok", Name: "state"})
	if l == nil || l.Config || len(l.Keys) != 0 {
		t.Fatalf("config false keyless list = %+v", l)
	}
}

func TestYANG11ConstructsCompile(t *testing.T) {
	files := map[string]string{
		"p1mod.yang": `module p1mod {
  yang-version 1.1;
  namespace "urn:test:p1";
  prefix p1;
  feature feat-a;
  feature feat-b { if-feature feat-a; }
  extension marker { argument value; }
  p1:marker "top";
  container c {
    if-feature "feat-a and feat-b";
    when "../enabled";
    must "count(../p1:x) > 0" {
      error-message "need x";
      error-app-tag "x-missing";
    }
    leaf enabled { type boolean; default true; }
    leaf x { type uint8; }
    leaf-list ll {
      type string;
      default "a";
      default "b";
      ordered-by user;
    }
    choice ch {
      default k1;
      case k1 { leaf a { type string; default "da"; } }
      case k2 { leaf b { type string; } }
    }
    action ping {
      input { leaf target { type string; mandatory true; } }
      output { leaf result { type string; } }
    }
    notification changed { leaf what { type string; } }
    anydata opaque;
    anyxml raw;
    leaf lr {
      type leafref {
        path "../p1:x";
        require-instance false;
      }
    }
    p1:marker "inside" {
      leaf ignored { type string; }
    }
  }
}`,
	}
	r := loadFiles(t, files)
	s := r.Schema()
	if got := s.Module("p1mod").Features; len(got) != 2 || got[0] != "feat-a" || got[1] != "feat-b" {
		t.Fatalf("features = %v", got)
	}
	ext := r.Extension(model.QName{Module: "p1mod", Name: "marker"})
	if ext == nil || !ext.HasArgument || ext.Argument != "value" {
		t.Fatalf("extension = %+v", ext)
	}
	c := s.RootData(model.QName{Module: "p1mod", Name: "c"})
	if c == nil {
		t.Fatal("container c missing")
	}
	if c.When != "../enabled" {
		t.Fatalf("when = %q", c.When)
	}
	if len(c.Must) != 1 || c.Must[0].Expr != "count(../p1:x) > 0" || c.Must[0].ErrorMessage != "need x" || c.Must[0].ErrorAppTag != "x-missing" {
		t.Fatalf("must = %+v", c.Must)
	}
	if c.Child(model.QName{Module: "p1mod", Name: "ignored"}) != nil {
		t.Fatal("unknown extension children compiled into schema")
	}
	ll := c.Child(model.QName{Module: "p1mod", Name: "ll"})
	if ll == nil || ll.OrderedBy != model.OrderedByUser || len(ll.Defaults) != 2 || ll.Defaults[0] != "a" || ll.Defaults[1] != "b" {
		t.Fatalf("leaf-list ll = %+v", ll)
	}
	// Choice default case and its default leaf.
	var ch *model.SchemaNode
	for _, n := range c.Children {
		if n.Kind == model.SchemaChoice {
			ch = n
		}
	}
	if ch == nil || ch.DefaultCase != "k1" {
		t.Fatalf("choice = %+v", ch)
	}
	if a := c.Child(model.QName{Module: "p1mod", Name: "a"}); a == nil || a.Default != "da" {
		t.Fatalf("default case leaf = %+v", a)
	}
	// Action + nested notification.
	act := c.Action(model.QName{Module: "p1mod", Name: "ping"})
	if act == nil || act.Kind != model.SchemaAction || act.Input() == nil || act.Output() == nil {
		t.Fatalf("action = %+v", act)
	}
	if act.Child(model.QName{Module: "p1mod", Name: "target"}) == nil {
		t.Fatal("action input parameter not indexed on action")
	}
	ntf := c.Notification(model.QName{Module: "p1mod", Name: "changed"})
	if ntf == nil || ntf.Kind != model.SchemaNotification || ntf.Child(model.QName{Module: "p1mod", Name: "what"}) == nil {
		t.Fatalf("nested notification = %+v", ntf)
	}
	if op := c.Child(model.QName{Module: "p1mod", Name: "opaque"}); op == nil || op.Kind != model.SchemaAnyData {
		t.Fatalf("anydata = %+v", op)
	}
	if raw := c.Child(model.QName{Module: "p1mod", Name: "raw"}); raw == nil || raw.Kind != model.SchemaAnyXML {
		t.Fatalf("anyxml = %+v", raw)
	}
	lr := c.Child(model.QName{Module: "p1mod", Name: "lr"})
	x := c.Child(model.QName{Module: "p1mod", Name: "x"})
	if lr == nil || lr.Type.LeafRefTarget != x || lr.Type.RequireInstance || !lr.Type.HasRequireInstance {
		t.Fatalf("leafref require-instance false = %+v", lr)
	}
}
