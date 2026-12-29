package main

import (
	"strings"
	"testing"
)

func TestProxyExceptionsStayUserOwned(t *testing.T) {
	for _, list := range []string{"", "127.0.0.1;<local>", "office.test;10.*.*.*;", "*.example\n172.16.0.0/12"} {
		m, current := testProxyControl(t)
		current.Bypass = list
		m.osProxy.bypassSep = ";"
		if strings.Contains(list, "\n") {
			m.osProxy.bypassSep = "\n"
		}
		write := m.osProxy.write
		m.osProxy.write = func(scope string, from, to proxySettings) error {
			if from.Bypass != to.Bypass {
				t.Fatalf("changed exceptions %q -> %q", from.Bypass, to.Bypass)
			}
			return write(scope, from, to)
		}
		if err := m.enable(); err != nil || len(m.lease.Added) != 0 {
			t.Fatal(err, m.lease)
		}
		current.Bypass = "new.test"
		m = &proxyControl{path: m.path, osProxy: m.osProxy}
		if err := m.start(); err != nil {
			t.Fatal(err)
		}
		if err := m.quit(); err != nil {
			t.Fatal(err)
		}
		a := trayAgent{control: &proxyControl{path: m.path, osProxy: m.osProxy}}
		if err := a.control.loadPreference(); err != nil {
			t.Fatal(err)
		}
		for _, up := range []bool{true, true, false, true, false} {
			if err := a.sync(up, !up); err != nil || current.Bypass != "new.test" {
				t.Fatal(err, current)
			}
		}
	}
}

func TestLegacyProxyExceptionRecovery(t *testing.T) {
	for _, sep := range []string{";", "\n"} {
		private := []string{"10.*.*.*", "192.168.*.*"}
		if sep == "\n" {
			private = []string{"10.0.0.0/8", "192.168.0.0/16"}
		}
		original := "office.test" + sep + private[0]
		managed := original + sep + private[1]
		for _, scenario := range []string{"desktop", "service", "quit"} {
			for _, list := range []string{managed, managed + sep + "new.test", "office.test", "", original} {
				m, current := testProxyControl(t)
				m.osProxy.bypassSep = sep
				before := *current
				before.Bypass = original
				*current = m.osProxy.local
				current.Bypass = list
				if err := m.store(proxyLease{Enabled: true, Scope: "user", Previous: &before, Added: private[1:]}); err != nil {
					t.Fatal(err)
				}
				want := list
				if list == managed {
					want = original
				}
				var err error
				switch scenario {
				case "desktop":
					err = m.start()
				case "service":
					err = (&trayAgent{control: m}).sync(true, false)
				case "quit":
					err = m.quit()
				}
				if err != nil || current.Bypass != want || len(m.lease.Added) != 0 {
					t.Fatalf("%s %q: got %q want %q, err %v", scenario, list, current.Bypass, want, err)
				}
				if scenario != "quit" {
					current.Bypass = managed
					if err = m.quit(); err != nil || current.Bypass != managed {
						t.Fatal("removed manual exception after migration", err)
					}
				}
			}
		}
	}
}

func TestMacBypassCommands(t *testing.T) {
	value := ""
	run := networkSetup(func(args ...string) (string, error) {
		if args[1] != "Office Wi-Fi" {
			t.Fatal(args)
		}
		switch args[0] {
		case "-getproxybypassdomains":
			if value == "" {
				return "There aren't any bypass domains set on Office Wi-Fi.\n", nil
			}
			return value + "\n", nil
		case "-setproxybypassdomains":
			value = strings.Join(args[2:], "\n")
			if value == "Empty" {
				value = ""
			}
			return "", nil
		}
		t.Fatal(args)
		return "", nil
	})
	for _, want := range []string{"*.test\n10.0.0.0/8\n172.16.0.0/12\n192.168.0.0/16", ""} {
		if err := run.setBypass("Office Wi-Fi", want); err != nil || value != want {
			t.Fatal(err, value)
		}
	}
}
