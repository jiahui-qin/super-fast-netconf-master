//go:build e2e

package e2e

import (
	"net"
	"net/http"
	"syscall"
	"testing"
	"time"
)

func TestCrossProtocolRESTCONFWriteNetconfRead(t *testing.T) {
	h := startServer(t)
	rc := h.restClient(t)
	nc := h.dialNETCONF(t, true)
	const sysPath = "/restconf/data/example-system:system"

	// Write via RESTCONF JSON, read via NETCONF get-config.
	seed := `{"example-system:system":{"hostname":"cross-1","interface":[` +
		`{"name":"eth0","mtu":1500,"admin-state":"up","description":"from-rest"}]}}`
	r := rc.do(t, http.MethodPut, sysPath, jsonCT, jsonCT, []byte(seed))
	assertStatus(t, r, http.StatusCreated)

	sys := systemFromData(t, nc.getConfig(t, "running", ""))
	if got := childText(sys, "hostname"); got != "cross-1" {
		t.Fatalf("NETCONF sees hostname %q, want cross-1", got)
	}
	iface := interfaceByName(t, sys, "eth0")
	if iface == nil {
		t.Fatalf("NETCONF get-config missing eth0 written by RESTCONF")
	}
	if got := childText(iface, "mtu"); got != "1500" {
		t.Errorf("NETCONF eth0 mtu = %q, want 1500", got)
	}
	if got := childText(iface, "admin-state"); got != "up" {
		t.Errorf("NETCONF eth0 admin-state = %q, want up", got)
	}
	if got := childText(iface, "description"); got != "from-rest" {
		t.Errorf("NETCONF eth0 description = %q, want from-rest", got)
	}

	// Write via NETCONF edit-config, read via RESTCONF JSON and XML.
	nc.editConfigOK(t, "running", "merge", "", exsysSystem(`<hostname>cross-2</hostname>`))
	r = restGetJSON(t, rc, sysPath)
	assertStatus(t, r, http.StatusOK)
	restSys := asObj(t, mustMapKey(t, parseJSONBody(t, r), "system"), "system")
	if got := asStr(t, mustMapKey(t, restSys, "hostname"), "hostname"); got != "cross-2" {
		t.Fatalf("RESTCONF sees hostname %q, want cross-2", got)
	}
	ifList := asArr(t, mustMapKey(t, restSys, "interface"), "interface")
	if len(ifList) != 1 {
		t.Fatalf("RESTCONF interface count = %d, want 1 after NETCONF edit", len(ifList))
	}
	if got := asStr(t, mustMapKey(t, asObj(t, ifList[0], "iface"), "name"), "name"); got != "eth0" {
		t.Fatalf("RESTCONF interface name = %q, want eth0", got)
	}

	r = restGetXML(t, rc, sysPath)
	assertStatus(t, r, http.StatusOK)
	xmlSys := parseXMLBody(t, r)
	if xmlSys.Name.Local != "system" || childText(xmlSys, "hostname") != "cross-2" {
		t.Fatalf("RESTCONF XML view = <%s> hostname %q", xmlSys.Name.Local, childText(xmlSys, "hostname"))
	}

	// RESTCONF leaf write visible to NETCONF too.
	r = rc.do(t, http.MethodPut, sysPath+"/hostname", jsonCT, jsonCT,
		[]byte(`{"example-system:hostname":"cross-3"}`))
	assertStatus(t, r, http.StatusNoContent)
	sys = systemFromData(t, nc.getConfig(t, "running", ""))
	if got := childText(sys, "hostname"); got != "cross-3" {
		t.Fatalf("NETCONF sees hostname %q after RESTCONF leaf PUT, want cross-3", got)
	}
	nc.closeSession(t)
}

func TestServerGracefulExitAndCleanup(t *testing.T) {
	for _, tc := range []struct {
		name string
		sig  syscall.Signal
	}{
		{"SIGTERM", syscall.SIGTERM},
		{"SIGINT", syscall.SIGINT},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startServer(t)
			lines := h.stdoutSnapshot()
			if len(lines) != 1 || lines[0] != "LIGHTY READY" {
				t.Fatalf("stdout lines = %#v, want exactly [LIGHTY READY]", lines)
			}
			netAddr, restAddr := h.netconfAddr, h.restconfAddr
			if err := h.stopWith(tc.sig, 7*time.Second); err != nil {
				t.Fatalf("graceful shutdown on %s: %v", tc.name, err)
			}
			for _, addr := range []string{netAddr, restAddr} {
				deadline := time.Now().Add(3 * time.Second)
				for {
					conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
					if err != nil {
						break
					}
					_ = conn.Close()
					if time.Now().After(deadline) {
						t.Fatalf("%s still accepting connections after shutdown", addr)
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
			lines = h.stdoutSnapshot()
			if len(lines) != 1 || lines[0] != "LIGHTY READY" {
				t.Fatalf("stdout after shutdown = %#v, want only [LIGHTY READY]", lines)
			}
		})
	}
}
