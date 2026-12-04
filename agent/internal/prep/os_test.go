package prep

import (
	"regexp"
	"testing"

	"github.com/pipilink/dbtun/agent/internal/dict"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/pseud"
)

// Данные проверок ОС (пакет os коллектора): значения Oracle Net, процессы, пути, адреса.
func osTx(t *testing.T) *tx {
	n := newNames(dict.Oracle)
	n.Add("SHOP1", pseud.KindDB)
	n.Add("db01.example.com", pseud.KindHost)
	n.Add("LSNR_SHOP", pseud.KindService)
	n.freeze()
	k := testKey(t)
	return newTx(pseud.New(k.Pseud(), namemap.New(), "2026-11-13"), n, dict.Oracle)
}

func TestNetValue(t *testing.T) {
	tx := osTx(t)
	for _, v := range []string{"REQUIRED", "requested", "(AES256, 3DES168, RC4_128)", "(TNSNAMES, EZCONNECT, HOSTNAME)",
		"ON", "off", "12", "(SHA256, SHA1)", "(TCP,IPC)", "extproc"} {
		if got := tx.netValue("SQLNET.X", v); got != v {
			t.Errorf("syntax word changed: %q -> %q", v, got)
		}
	}
	got := tx.netValue("TCP.INVITED_NODES", "(10.0.0.5, app01.corp.local, 192.168.1.0/24, 127.0.0.1, dbclient)")
	if !regexp.MustCompile(`^\(IP_[0-9A-Z]{10}, H_[0-9A-Z]{10}, IP_[0-9A-Z]{10}/24, 127\.0\.0\.1, H_[0-9A-Z]{10}\)$`).
		MatchString(got) {
		t.Errorf("node list: %s", got)
	}
	got = tx.netValue("LOG_DIRECTORY", "/u01/app/oracle/diag/tnslsnr/db01.example.com/lsnr_shop/trace")
	if !regexp.MustCompile(`^/u01/app/oracle/diag/tnslsnr/H_[0-9A-Z]{10}/N_[0-9A-Z]{10}/trace$`).MatchString(got) {
		t.Errorf("path value: %s", got)
	}
	if got = tx.netValue("WALLET_LOCATION", "(SOURCE=(METHOD=FILE)(METHOD_DATA=(DIRECTORY=/u01/app/oracle/wallet)))"); !regexp.
		MustCompile(`^\(SOURCE=\(METHOD=FILE\)\(METHOD_DATA=\(DIRECTORY=/u01/app/oracle/F_[0-9A-Z]{10}\)\)\)$`).MatchString(got) {
		t.Errorf("wallet location: %s", got)
	}
}

func TestOSProcessAndAddresses(t *testing.T) {
	tx := osTx(t)
	for _, p := range []string{"tnslsnr", "sshd", "java", "oracle"} {
		if got := tx.ident("ident.program", "process", p, nil); got != p {
			t.Errorf("known process changed: %s -> %s", p, got)
		}
	}
	if got := tx.ident("ident.program", "process", "ora_d000_shop1", nil); !regexp.MustCompile(`^ora_d000_D_[0-9A-Z]{10}$`).
		MatchString(got) {
		t.Errorf("instance process: %s", got)
	}
	if got := tx.ident("ident.program", "process", "billing_srv", nil); got == "billing_srv" {
		t.Errorf("client program kept: %s", got)
	}
	for _, a := range []string{"::", "::1", "0.0.0.0", "127.0.0.1"} {
		if got := tx.ip(a); got != a {
			t.Errorf("special address changed: %s -> %s", a, got)
		}
	}
	if got := tx.ip("10.1.2.3"); got == "10.1.2.3" {
		t.Errorf("private address kept")
	}
	if got := tx.ident("ident.service", "listener", "LISTENER", nil); got != "LISTENER" {
		t.Errorf("default listener name changed: %s", got)
	}
	if got := tx.ident("ident.service", "listener", "LSNR_SHOP", nil); got == "LSNR_SHOP" {
		t.Errorf("client listener name kept")
	}
}

func TestOSPaths(t *testing.T) {
	tx := osTx(t)
	got := tx.path("/opt/oracle/product/19c/dbhome_1/network/admin")
	if got != "/opt/oracle/product/19c/dbhome_1/network/admin" {
		t.Errorf("common path changed: %s", got)
	}
	got = tx.path("/u01/app/oracle/diag/tnslsnr/db01.example.com/listener/alert")
	if !regexp.MustCompile(`^/u01/app/oracle/diag/tnslsnr/H_[0-9A-Z]{10}/listener/alert$`).MatchString(got) {
		t.Errorf("host directory: %s", got)
	}
	got = tx.path("/home/oracle/scripts/backup_shop1.sh")
	if !regexp.MustCompile(`^/home/oracle/scripts/F_[0-9A-Z]{10}1\.sh$`).MatchString(got) {
		t.Errorf("script: %s", got)
	}
}
