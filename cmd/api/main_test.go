package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/cmd/api/httpapi"
	"github.com/qwid-org/qwid-node/cmd/api/index"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
)

func TestMain(m *testing.M) {
	if err := common.SetChainTag([32]byte{1}); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func fakeDeps(f *node.Fake) deps {
	return deps{
		connect: func(string) (node.Node, error) { return f, nil },
		genesis: func(string) ([32]byte, *httpapi.GenesisInfo, error) {
			return [32]byte{1}, &httpapi.GenesisInfo{ChainID: 23, BlockInterval: 10, MaxGasPrice: 100000}, nil
		},
	}
}

// start runs the service until the test ends and returns its base URL, or
// the error it stopped with before serving.
func start(t *testing.T, d deps, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	addr, done := make(chan string, 1), make(chan error, 1)
	d.ready = func(a string) { addr <- a }
	go func() { done <- run(ctx, append([]string{"-listen", "127.0.0.1:0"}, args...), d) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("run did not return after its context ended")
		}
	})
	select {
	case a := <-addr:
		return "http://" + a, nil
	case err := <-done:
		done <- err
		return "", err
	case <-time.After(10 * time.Second):
		t.Fatal("neither serving nor stopped")
		return "", nil
	}
}

func getJSON(t *testing.T, url string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

func TestStartRefusesGenesisOfOtherChain(t *testing.T) {
	d := fakeDeps(node.NewFake([32]byte{2}))
	db := filepath.Join(t.TempDir(), "index.db")
	_, err := start(t, d, "-db", db, "-genesis", "/some/genesis.json")
	if err == nil || !strings.Contains(err.Error(), "genesis file /some/genesis.json is of chain tag 01") ||
		!strings.Contains(err.Error(), "the node answers 02") {
		t.Fatal(err)
	}
	if _, e := os.Stat(db); e == nil {
		t.Fatal("an index was created for a refused start")
	}
}

func TestStartRefusesIndexOfOtherChain(t *testing.T) {
	db := filepath.Join(t.TempDir(), "index.db")
	s, err := index.OpenSQLite(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Pin([32]byte{9}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	_, err = start(t, fakeDeps(node.NewFake([32]byte{1})), "-db", db)
	if err == nil || !strings.Contains(err.Error(), "index "+db+" belongs to chain tag 09") ||
		!strings.Contains(err.Error(), "start with a new -db file") {
		t.Fatal(err)
	}
}

func TestStartRefusesSecondInstance(t *testing.T) {
	db := filepath.Join(t.TempDir(), "index.db")
	if _, err := start(t, fakeDeps(node.NewFake([32]byte{1})), "-db", db); err != nil {
		t.Fatal(err)
	}
	_, err := start(t, fakeDeps(node.NewFake([32]byte{1})), "-db", db)
	if err == nil || !strings.Contains(err.Error(), "another cmd/api holds "+db) {
		t.Fatal(err)
	}
}

func TestStartNodeUnreachable(t *testing.T) {
	d := fakeDeps(nil)
	d.connect = func(string) (node.Node, error) { return nil, fmt.Errorf("no node at 127.0.0.1") }
	if _, err := start(t, d, "-db", filepath.Join(t.TempDir(), "index.db")); err == nil || !strings.Contains(err.Error(), "no node") {
		t.Fatal(err)
	}
}

func TestServesAfterStart(t *testing.T) {
	f := node.NewFake([32]byte{1})
	f.AddBlock()
	dir := t.TempDir()
	keys := filepath.Join(dir, "keys")
	os.WriteFile(keys, []byte("# exchanges\n"+strings.Repeat("ab", 32)+" exchange-one\n\n"), 0o600)
	url, err := start(t, fakeDeps(f), "-db", filepath.Join(dir, "sub", "index.db"), "-genesis", "g.json", "-api-keys", keys)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := getJSON(t, url+"/v1/health"); code != 200 || body["node"] != true {
		t.Fatal(code, body)
	}
	if code, body := getJSON(t, url+"/v1/network"); code != 200 || body["blockInterval"] != 10.0 {
		t.Fatal(code, body)
	}
	f.AddBlock()
	f.AddBlock()
	deadline := time.Now().Add(10 * time.Second)
	for {
		code, body := getJSON(t, url+"/v1/blocks/latest")
		if code == 200 && body["height"] == 3.0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the index did not follow the node: %d %v", code, body)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestBadAPIKeysFile(t *testing.T) {
	dir := t.TempDir()
	keys := filepath.Join(dir, "keys")
	os.WriteFile(keys, []byte("not-a-hash name\n"), 0o600)
	_, err := start(t, fakeDeps(node.NewFake([32]byte{1})), "-db", filepath.Join(dir, "index.db"), "-api-keys", keys)
	if err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Fatal(err)
	}
}

func TestNonCirculatingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts")
	a, b := common.AddressText([20]byte{1}), "0x"+strings.Repeat("0b", 20)
	os.WriteFile(path, []byte("# project\n"+a+"  Treasury,  2 of 3\n\n"+b+" Team\n"), 0o600)
	list, err := readNonCirculating(path)
	if err != nil || len(list) != 2 || list[0].Address != [20]byte{1} || list[0].Label != "Treasury, 2 of 3" || list[1].Label != "Team" {
		t.Fatal(list, err)
	}
	for text, want := range map[string]string{
		"": "names 0 accounts", a + "\n": "line 1", a + " x\n" + a + " y\n": "line 2: the address is listed twice",
		strings.Repeat("0b", 20) + " bare hex\n": "0x", a[:41] + "q x\n": "line 1",
	} {
		os.WriteFile(path, []byte(text), 0o600)
		_, err := start(t, fakeDeps(node.NewFake([32]byte{1})), "-db", filepath.Join(t.TempDir(), "index.db"), "-non-circulating", path)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", text, err, want)
		}
	}
}
