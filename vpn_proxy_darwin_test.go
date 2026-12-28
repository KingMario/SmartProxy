package main

import "testing"

func TestGlobalProxyIgnoresScopedWiFi(t *testing.T) {
	const scoped = `
  __SCOPED__ : <dictionary> {
    en0 : <dictionary> {
      HTTPEnable : 1
      HTTPProxy : 127.0.0.1
      HTTPPort : 17890
    }
  }
}`
	if globalFields("<dictionary> {" + scoped)["HTTPEnable"] != "" {
		t.Fatal("Wi-Fi proxy reported globally")
	}
	if globalFields("<dictionary> {\n  HTTPEnable : 0" + scoped)["HTTPEnable"] != "0" {
		t.Fatal("scoped value masked global proxy")
	}
}
