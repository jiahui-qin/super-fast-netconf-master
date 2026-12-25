// Command netconf is a minimal NETCONF over SSH client example for lighty-go.
// It connects to a running "lighty serve" instance using the netconf subsystem,
// exchanges hellos with RFC 6242 end-of-message framing (base:1.0 only, so both
// sides use EOM), issues get-config and close-session, and prints the replies.
//
// Run from the repository root (with bin/lighty serve already running):
//
//	go run ./examples/netconf --addr 127.0.0.1:8300 --user admin --password admin
//
// The example accepts any host key because "lighty serve" generates an
// ephemeral SSH host key when --host-key is not supplied; do not use
// InsecureIgnoreHostKey in production code.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"log"
	"time"

	"golang.org/x/crypto/ssh"
)

const eom = "]]>]]>"

const clientHello = `<?xml version="1.0" encoding="UTF-8"?>
<hello xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">
  <capabilities>
    <capability>urn:ietf:params:netconf:base:1.0</capability>
  </capabilities>
</hello>` + eom

const getConfigRPC = `<rpc message-id="101" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">
  <get-config>
    <source><running/></source>
  </get-config>
</rpc>` + eom

const closeSessionRPC = `<rpc message-id="102" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">
  <close-session/>
</rpc>` + eom

func main() {
	addr := flag.String("addr", "127.0.0.1:8300", "NETCONF over SSH address")
	user := flag.String("user", "admin", "username")
	password := flag.String("password", "admin", "password")
	flag.Parse()

	client, err := ssh.Dial("tcp", *addr, &ssh.ClientConfig{
		User:            *user,
		Auth:            []ssh.AuthMethod{ssh.Password(*password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // demo only; pin the host key in production
		Timeout:         5 * time.Second,
	})
	if err != nil {
		log.Fatalf("ssh dial: %v", err)
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		log.Fatalf("ssh session: %v", err)
	}
	defer session.Close()

	stdin, err := session.StdinPipe()
	if err != nil {
		log.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		log.Fatalf("stdout pipe: %v", err)
	}
	if err := session.RequestSubsystem("netconf"); err != nil {
		log.Fatalf("subsystem netconf: %v", err)
	}

	reader := bufio.NewReader(stdout)
	readMessage := func() string {
		msg, err := readEOM(reader)
		if err != nil {
			log.Fatalf("read netconf message: %v", err)
		}
		return msg
	}
	sendMessage := func(msg string) {
		if _, err := stdin.Write([]byte(msg)); err != nil {
			log.Fatalf("write netconf message: %v", err)
		}
	}

	// Server hello arrives first; then we send ours and issue the RPCs.
	serverHello := readMessage()
	fmt.Println("--- server hello ---")
	fmt.Println(serverHello)
	sendMessage(clientHello)

	sendMessage(getConfigRPC)
	fmt.Println("--- get-config reply ---")
	fmt.Println(readMessage())

	sendMessage(closeSessionRPC)
	fmt.Println("--- close-session reply ---")
	fmt.Println(readMessage())
}

// readEOM reads one RFC 6242 end-of-message framed document.
func readEOM(r *bufio.Reader) (string, error) {
	var buf bytes.Buffer
	for {
		b, err := r.ReadByte()
		if err != nil {
			return "", err
		}
		buf.WriteByte(b)
		if buf.Len() >= len(eom) && bytes.HasSuffix(buf.Bytes(), []byte(eom)) {
			return string(buf.Bytes()[:buf.Len()-len(eom)]), nil
		}
		if buf.Len() > 8<<20 {
			return "", fmt.Errorf("message exceeds 8 MiB")
		}
	}
}
