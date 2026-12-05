// dbtun-prep — этап подготовки у клиента: ключ, псевдонимизация каталога запуска, карта имён.
// Спецификация: docs/spec/pseudonymization.md.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pipilink/dbtun/agent/internal/apply"
	"github.com/pipilink/dbtun/agent/internal/keys"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/oscheck"
	"github.com/pipilink/dbtun/agent/internal/prep"
	"github.com/pipilink/dbtun/agent/internal/pull"
	"github.com/pipilink/dbtun/agent/internal/region"
	"github.com/pipilink/dbtun/agent/internal/registry"
	"github.com/pipilink/dbtun/agent/internal/reveal"
	"github.com/pipilink/dbtun/agent/internal/sealed"
	"github.com/pipilink/dbtun/agent/internal/update"
	"github.com/pipilink/dbtun/agent/internal/upload"
)

const version = "0.1.62"

const usage = `dbtun-prep ` + version + `

  dbtun-prep init [--region ru|global] [--key FILE]     create a client key, print the recovery phrase and key_id
  dbtun-prep restore [--region ru|global] [--key FILE]  restore the key from the recovery phrase (read from stdin)
  dbtun-prep pack RUN_DIR [--out DIR] [--key FILE] [--map FILE] [--delete-raw] [--send [--upload FILE] [--allow-http]]
                                                        pseudonymize a run directory into an archive; --send: then
                                                        send the encrypted archive to the service (as send does)
  dbtun-prep send FILE.age [--upload FILE] [--allow-http]
                                                        send an encrypted archive to the service with an upload key
                                                        (issued in the web: Organization -> Upload keys)
  dbtun-prep send --check [--upload FILE] [--allow-http] [--key FILE]
                                                        check the network path, the upload key and the client key;
                                                        sends nothing
  dbtun-prep pull [--out DIR] [--upload FILE] [--key FILE] [--map FILE] [--journal FILE] [--trust SIGNER.pub]...
                  [--jobs-dir DIR] [--jobs-only] [--allow-http] [--quiet] [--dry-run]
                                                        fetch the cards approved in the service for the databases this
                                                        server packed (upload key with the "cards" right), check them
                                                        as reveal does and write DIR/<card>/{check,apply,rollback}.sql;
                                                        and the jobs of targeted collection issued for these databases
                                                        (any upload key) to --jobs-dir (default ~/dbtun/jobs) with the
                                                        real DBID and PDB — dbtun-collect --jobs runs them; applies and
                                                        collects nothing; --jobs-only: only the jobs
  dbtun-prep job FILE [--out FILE] [--key FILE] [--map FILE]
                                                        reveal the names in a job file of targeted collection downloaded
                                                        in the web (PostgreSQL: the columns of the condition) with the
                                                        name map, in place (--out — elsewhere); a job taken by pull is
                                                        revealed already
  dbtun-prep apply [--conf FILE] [--out DIR] [--upload FILE] [--key FILE] [--map FILE] [--journal FILE]
                   [--trust SIGNER.pub]... [--allow-http] [--quiet] [--dry-run]
                                                        pull, then apply one card in a window of apply.conf: only a
                                                        card approved in the browser with the client key ("apply
                                                        automatically"), an allowed template, a database with a db line
                                                        (Oracle, sqlplus) or a pg line (PostgreSQL, psql); one card per
                                                        window; any error or guard stops it (no rollback)
  dbtun-prep apply init [--key-id ID] --dbid D_… [--pdb D_…|NAME] [--dbms oracle|postgres] --window 'DAYS HH:MM-HH:MM'...
                   [--templates 'T1 T2'] [--tz ZONE] [--docker|--podman NAME [--exec-user USER]] [--connect CONNECT] [--conf FILE] [--key FILE] [--map FILE] [--no-check]
                   [--dry-run]
                                                        write apply.conf for one database: DBID and PDB of the snapshot
                                                        (pseudonyms from the web: Snapshot -> Automatic apply; revealed
                                                        with the name map; --key-id: the snapshot's client key must be
                                                        this server's), windows, templates; checks that CONNECT
                                                        reaches that database; other databases of the file stay;
                                                        prints the crontab line
  dbtun-prep run CARD [--out DIR] [--connect CONNECT] [--docker|--podman NAME [--exec-user USER]] [--conf FILE]
                 [--upload FILE] [--allow-http] [--key FILE] [--map FILE] [--no-report] [--dry-run] [--rollback]
                                                        run a revealed card by hand: check.sql (where present), then
                                                        apply.sql, as automatic apply does (a db or pg line of apply.conf
                                                        for this database, if any; else '/ as sysdba' or psql here);
                                                        output on the screen and in DIR/<card>/run-<time>/; applied: the
                                                        service marks the card applied at the start of apply.sql — at
                                                        once (upload key with the cards right) or when the next
                                                        snapshot packed here is uploaded; --rollback: rollback.sql
                                                        instead (approved with the card), DIR/<card>/rollback-<time>/,
                                                        the card is marked rolled back the same way
  dbtun-prep applied CARD [--at TIME] [--snapshot ID] [--out DIR] [--upload FILE] [--allow-http]
                                                        mark a pulled card applied in the service (TIME: ISO 8601 or
                                                        "YYYY-MM-DD HH:MM" local time; default now)
  dbtun-prep update [--check] [--version V] [--from FILE|DIR] [--service URL] [--upload FILE] [--key FILE]
                   [--prefix DIR] [--keep N] [--force] [--allow-http] [--quiet]
                                                        update the installed kit (collector and dbtun-prep) from the
                                                        service or an offline kit: the SHA256SUMS signature is checked
                                                        with the region key built into this dbtun-prep, then each file;
                                                        the new version goes next to the old ones, current switches to
                                                        it; --check: only tell whether a newer kit is available
  dbtun-prep values IN.jsonl [--key FILE] [--map FILE] [--dry-run]
                                                        pseudonymize values by class ({"id","class","kind","value"}
                                                        per line) with the same map; JSON Lines to stdout
  dbtun-prep reveal CARD.json [--out DIR] [--trust SIGNER.pub]... [--approved SHA256] [--key FILE] [--map FILE]
                     [--journal FILE] [--dry-run]
                                                        check a signed card from the service (signature, key_id,
                                                        script hash) and write its scripts with real names to
                                                        DIR/<card>/{check,apply,rollback}.sql and reveal.txt
  dbtun-prep open FILE.sealed [--out FILE] [--reveal] [--key FILE] [--map FILE]
                                                        decrypt a report or card sealed by the service to the client
                                                        key (dbtun-sealed/1); --reveal: real names in the text
  dbtun-prep map stats [--key FILE] [--map FILE]        show the name map summary
  dbtun-prep map merge OTHER_MAP [--key FILE] [--map FILE]
                                                        merge a map from another installation (same key)
  dbtun-prep selftest [--dir DIR]                       check that dbtun-prep works on this server: files (in DIR,
                                                        default the temporary directory), programs, local network,
                                                        randomness (the installer runs it before installing)
  dbtun-prep version

Defaults: key ~/.dbtun/client.key, map ~/.dbtun/names.map (for another key: the same name with .map),
reveal journal reveal.log and run journal runs.json next to the key (hashes only, no names), upload key
~/.dbtun/upload.token (0600),
pulled cards ~/dbtun/cards (DIR/pulled.json: what is pulled, no names), auto-apply settings ~/.dbtun/apply.conf
(no file: apply only pulls; DIR/auto.json: attempts, no names; logs in DIR/<card>/auto-<time>/).
update: the kit where this dbtun-prep is installed (PREFIX/kit/<version>, PREFIX/current); service address from
--service, the upload key, then PREFIX/current/SERVICE; 3 versions kept (--keep). When the service has a newer kit,
send, pull, applied and apply say so (with --quiet: once per version).
Only the encrypted .age is sent (https; proxy from HTTPS_PROXY); the key, the map and the .tar.gz never leave.
Exit codes: 0 ok, 1 refused (nothing written or sent; pull: a card failed its checks, the others are written),
2 error, 3 not delivered: the archive stays on disk — upload it in the web or send it later (send: service
unreachable; pack --send: any reason); pull, applied, apply, update: service unreachable. apply: 1 — the attempt
stopped (guard), failed or was refused. run: 1 — a guard stopped it or a script failed (the service is not told). update: 1 — the kit signature or a file does not match (nothing installed).
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version", "--version", "-v", "help", "--help", "-h":
	default:
		// ядро старше 2.6.32: рантайм Go упал бы при первом открытии файла — отказать понятно, до любой работы
		if err := oscheck.Check(); err != nil {
			fmt.Fprintln(os.Stderr, "dbtun-prep:", err)
			os.Exit(2)
		}
	}
	var err error
	switch os.Args[1] {
	case "init":
		err = cmdInit(os.Args[2:], false)
	case "restore":
		err = cmdInit(os.Args[2:], true)
	case "pack":
		err = cmdPack(os.Args[2:])
	case "map":
		err = cmdMap(os.Args[2:])
	case "values":
		err = cmdValues(os.Args[2:])
	case "reveal":
		err = cmdReveal(os.Args[2:])
	case "open":
		err = cmdOpen(os.Args[2:])
	case "send":
		err = cmdSend(os.Args[2:])
	case "pull":
		err = cmdPull(os.Args[2:])
	case "job":
		err = cmdJob(os.Args[2:])
	case "applied":
		err = cmdApplied(os.Args[2:])
	case "run":
		err = cmdRun(os.Args[2:])
	case "apply":
		err = cmdApply(os.Args[2:])
	case "update":
		err = cmdUpdate(os.Args[2:])
	case "selftest":
		err = cmdSelftest(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Printf("dbtun-prep %s (collector releases: %s)\n", version, strings.Join(registry.Known(), ", "))
		ks, kerr := region.All()
		if kerr != nil {
			err = kerr
			break
		}
		for _, k := range ks {
			fmt.Printf("region key %s (%s, %s): age %s, signer %s\n", k.Name, k.Region, k.Env, k.Age, k.Signer.ID)
		}
		if len(ks) == 0 {
			fmt.Println("region keys: none in this build (archives are not encrypted, cards need --trust)")
		}
		if region.DevBuild() {
			fmt.Println("DEVELOPMENT BUILD (devkeys): trusts development region keys — not for client data")
		}
	case "help", "--help", "-h":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	kitHint()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dbtun-prep:", err)
		var nd *notDelivered
		if errors.As(err, &nd) && nd.code != 0 {
			os.Exit(nd.code)
		}
		if prep.IsRefusal(err) || reveal.IsRefusal(err) || upload.IsRefusal(err) {
			os.Exit(1)
		}
		if upload.IsUnreachable(err) {
			os.Exit(3)
		}
		os.Exit(2)
	}
}

// parse разбирает флаги в любом месте командной строки; возвращает позиционные аргументы.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			pos = append(pos, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue
		}
		if f := fs.Lookup(name); f != nil {
			if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
				continue
			}
			if i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
		}
	}
	return pos, fs.Parse(flags)
}

func mapPath(keyPath, m string) string {
	if m != "" {
		return m
	}
	if keyPath == keys.DefaultPath() {
		return filepath.Join(filepath.Dir(keyPath), "names.map")
	}
	return strings.TrimSuffix(keyPath, filepath.Ext(keyPath)) + ".map"
}

func cmdInit(args []string, restore bool) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	region := fs.String("region", "", "ru or global")
	keyPath := fs.String("key", keys.DefaultPath(), "key file")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if !keys.ValidRegion(*region) {
		return fmt.Errorf("--region ru|global is required")
	}
	var k *keys.Key
	var err error
	if restore {
		fmt.Fprintln(os.Stderr, "recovery phrase:")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		k, err = keys.ParsePhrase(line, *region)
	} else {
		k, err = keys.Generate(*region)
	}
	if err != nil {
		return err
	}
	if err := k.Save(*keyPath); err != nil {
		return err
	}
	fmt.Printf("key:    %s (0600)\nkey_id: %s\nregion: %s\n", *keyPath, k.ID(), k.Region)
	if !restore {
		fmt.Printf("\nrecovery phrase (write it down and keep it off the servers; it is shown once):\n\n  %s\n\n",
			k.Phrase())
		fmt.Println("Without the key or the phrase, names in reports cannot be revealed. The service never gets it.")
	}
	return nil
}

func cmdPack(args []string) error {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	out := fs.String("out", ".", "parent directory for dbtun-out-<run>")
	keyPath := fs.String("key", keys.DefaultPath(), "key file")
	mp := fs.String("map", "", "name map file")
	del := fs.Bool("delete-raw", false, "delete the run directory after success")
	send := fs.Bool("send", false, "send the encrypted archive to the service after packing")
	up := fs.String("upload", upload.DefaultPath(), "upload key file (dbtun-upload/1)")
	allowHTTP := fs.Bool("allow-http", false, "allow an http service address (development stand only)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return fmt.Errorf("pack needs exactly one RUN_DIR")
	}
	k, err := keys.Load(*keyPath)
	if err != nil {
		return err
	}
	rk, err := region.For(k.Region)
	if err != nil {
		return err
	}
	// карточки, применённые здесь dbtun-prep run, о которых сервис ещё не знает, — со снимком (prep.applied)
	runsPath := filepath.Join(filepath.Dir(*keyPath), apply.RunsFile)
	runs, lerr := apply.LoadRuns(runsPath)
	if lerr != nil {
		fmt.Fprintf(os.Stderr, "note: %v — applied cards are not added to this snapshot\n", lerr)
	}
	pending := apply.Pending(runs, k.ID(), time.Now())
	var marks []prep.Applied
	for _, r := range pending {
		m := prep.Applied{Card: r.Card, Snapshot: r.Snapshot, RunID: r.RunID, SHA256: r.SHA256, Finished: r.Finished}
		if r.Status == apply.RolledBack {
			m.RolledBackAt = r.Started
		} else {
			m.AppliedAt = r.Started
		}
		marks = append(marks, m)
	}
	rep, err := prep.Pack(prep.Options{RunDir: pos[0], OutDir: *out, Key: k, MapPath: mapPath(*keyPath, *mp),
		Version: version, DeleteRaw: *del, Encrypt: rk, Applied: marks})
	if err != nil {
		return err
	}
	fmt.Printf("archive: %s\nreport:  %s\n", rep.Archive, filepath.Join(rep.OutDir, "report.txt"))
	switch {
	case rk == nil:
		fmt.Printf("note: no region key for %s in this build — the archive is not encrypted\n", k.Region)
	case rk.Dev():
		fmt.Printf("upload:  %s (age, DEVELOPMENT region key %s — not for client data)\n", rep.Encrypted, rk.Name)
	default:
		fmt.Printf("upload:  %s (age, region key %s)\n", rep.Encrypted, rk.Name)
	}
	fmt.Printf("names replaced: %d, warnings: %d, map: %d entries (%d new)\n", sumMap(rep.ByKind),
		len(rep.Warnings), rep.MapTotal, rep.MapNew)
	if !*del {
		fmt.Printf("note: %s still contains real names; delete it when no longer needed (--delete-raw)\n", pos[0])
	}
	if len(marks) > 0 {
		ids := make([]string, len(marks))
		for i, m := range marks { // одна карточка — применение и откат после него: две записи, у каждой — своё
			ids[i] = m.Card + " applied"
			if m.RolledBackAt != "" {
				ids[i] = m.Card + " rolled back"
			}
		}
		fmt.Printf("runs:    %s here (dbtun-prep run) — go with this snapshot, the service marks the card(s) when it "+
			"is uploaded\n", strings.Join(ids, ", "))
	}
	if !*send {
		return nil
	}
	// архив уже готов: любая неудача отправки — код 3, архив остаётся для загрузки в вебе
	if rep.Encrypted == "" {
		return &notDelivered{code: 3, archive: rep.Archive, err: fmt.Errorf("the archive is not encrypted (no region " +
			"key in this build) — only an encrypted archive is sent")}
	}
	if err := sendArchive(*up, rep.Encrypted, *allowHTTP); err != nil {
		return &notDelivered{code: 3, archive: rep.Encrypted, err: err}
	}
	if len(pending) > 0 { // снимок принят — отметки дошли, со следующими снимками они не уходят
		apply.Delivered(runs, pending, "snapshot")
		if err := apply.SaveRuns(runsPath, runs); err != nil {
			fmt.Fprintf(os.Stderr, "note: run journal %s: %v\n", runsPath, err)
		}
	}
	return nil
}

// notDelivered — архив не доставлен в сервис; он остаётся на диске (код выхода code).
type notDelivered struct {
	code    int
	archive string
	err     error
}

func (e *notDelivered) Error() string {
	return fmt.Sprintf("not sent: %v\nthe archive stays here: %s — upload it in the web (Snapshots -> Upload) or later "+
		"with: dbtun-prep send %s", e.err, e.archive, e.archive)
}

func (e *notDelivered) Unwrap() error { return e.err }

func sendOptions(allowHTTP bool) upload.Options {
	return upload.Options{AllowHTTP: allowHTTP, UserAgent: "dbtun-prep/" + version, Log: os.Stderr, Kit: noteKit}
}

// kitNote — последняя версия комплекта из ответов сервиса (заголовок X-Dbtun-Kit), если она новее этой.
var kitNote struct {
	sync.Mutex
	latest string
	quiet  bool // --quiet (cron): подсказка — один раз на версию
}

func noteKit(v string) {
	kitNote.Lock()
	defer kitNote.Unlock()
	if update.Newer(v, version) && (kitNote.latest == "" || update.Newer(v, kitNote.latest)) {
		kitNote.latest = v
	}
}

// kitHint — «есть новая версия комплекта»; с --quiet — один раз на версию (помнит ~/.dbtun/kit.notice).
func kitHint() {
	kitNote.Lock()
	v, quiet := kitNote.latest, kitNote.quiet
	kitNote.Unlock()
	if v == "" {
		return
	}
	if quiet {
		p := filepath.Join(filepath.Dir(keys.DefaultPath()), "kit.notice")
		if old, err := os.ReadFile(p); err == nil && strings.TrimSpace(string(old)) == v {
			return
		}
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		_ = os.WriteFile(p, []byte(v+"\n"), 0o600)
	}
	fmt.Fprintf(os.Stderr, "note: dbtun kit %s is available (this dbtun-prep is %s): dbtun-prep update\n", v, version)
}

func sendArchive(upPath, archive string, allowHTTP bool) error {
	c, err := upload.Load(upPath)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	fmt.Printf("sending: %s -> %s (upload key %s)\n", filepath.Base(archive), c.Service, c.KeyID())
	res, err := upload.Send(ctx, c, archive, sendOptions(allowHTTP))
	if err != nil {
		return err
	}
	state := "new"
	if !res.Created {
		state = "already uploaded"
	}
	fmt.Printf("sent:    snapshot %s (%s), findings: %s\nopen:    %s\n", res.Snapshot, state,
		upload.Summary(res.Findings), res.Link)
	return nil
}

// cmdSend — отправить готовый архив .age по ключу загрузки; --check — только проверить путь и ключи.
func cmdSend(args []string) error {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	up := fs.String("upload", upload.DefaultPath(), "upload key file (dbtun-upload/1)")
	allowHTTP := fs.Bool("allow-http", false, "allow an http service address (development stand only)")
	check := fs.Bool("check", false, "check the network path and the keys, send nothing")
	keyPath := fs.String("key", keys.DefaultPath(), "client key file (for --check)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *check {
		if len(pos) != 0 {
			return fmt.Errorf("send --check takes no files")
		}
		return sendCheck(*up, *keyPath, *allowHTTP)
	}
	if len(pos) != 1 {
		return fmt.Errorf("send needs exactly one FILE.age")
	}
	if err := sendArchive(*up, pos[0], *allowHTTP); err != nil {
		if upload.IsUnreachable(err) {
			return &notDelivered{code: 3, archive: pos[0], err: err}
		}
		return err
	}
	return nil
}

func sendCheck(upPath, keyPath string, allowHTTP bool) error {
	c, err := upload.Load(upPath)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	info, err := upload.Check(ctx, c, sendOptions(allowHTTP))
	if err != nil {
		return err
	}
	env := info.Env
	if env == "dev" {
		env = "dev — development service, not for client data"
	}
	fmt.Printf("service: %s — region %s (%s), archives up to %d MB\n", c.Service, orNone(info.Region), env,
		info.MaxUploadMB)
	fmt.Printf("upload key: %s \"%s\" — organization \"%s\", rights: %s\n", info.ID, info.Name, info.OrgName,
		strings.Join(info.Scopes, ", "))
	if !info.Encryption {
		fmt.Println("note: the service has no region key — it cannot decrypt .age archives")
	}
	k, kerr := keys.Load(keyPath)
	switch {
	case kerr != nil:
		fmt.Printf("client key: %s not read (%v) — skipped\n", keyPath, kerr)
	case info.Region != "" && k.Region != info.Region:
		return &upload.Refused{Detail: fmt.Sprintf("client key %s is of region %s, the service is region %s: its "+
			"archives are not accepted there", k.ID(), k.Region, info.Region)}
	case contains(info.KeyIDs, k.ID()):
		fmt.Printf("client key: %s — bound to the organization\n", k.ID())
	case len(info.KeyIDs) == 0:
		fmt.Printf("client key: %s — the first archive will bind it to the organization\n", k.ID())
	default:
		return &upload.Refused{Detail: fmt.Sprintf("client key %s is not bound to the organization, which has other "+
			"client keys: the first archive of a new key is uploaded by a DBA in the web (or restore the "+
			"organization key here: dbtun-prep restore)", k.ID())}
	}
	fmt.Println("ok: this server can send snapshots (dbtun-prep pack RUN_DIR --send)")
	if contains(info.Scopes, "cards") {
		fmt.Println("ok: and pull approved cards (dbtun-prep pull)")
	}
	return nil
}

func defaultCards() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "dbtun-cards"
	}
	return filepath.Join(home, "dbtun", "cards")
}

// cmdPull — забрать одобренные карточки своих баз и раскрыть скрипты; ничего не применяет.
// pullFlags — общие ключи pull и apply.
type pullFlags struct {
	out, up, keyPath, mp, journal *string
	allowHTTP, quiet, dry         *bool
	trust                         multi
}

func newPullFlags(fs *flag.FlagSet) *pullFlags {
	f := &pullFlags{
		out:       fs.String("out", defaultCards(), "directory for <card>/ and pulled.json"),
		up:        fs.String("upload", upload.DefaultPath(), "upload key file (dbtun-upload/1) with the cards right"),
		keyPath:   fs.String("key", keys.DefaultPath(), "key file"),
		mp:        fs.String("map", "", "name map file"),
		journal:   fs.String("journal", "", "reveal journal (default: reveal.log next to the key)"),
		allowHTTP: fs.Bool("allow-http", false, "allow an http service address (development stand only)"),
		quiet:     fs.Bool("quiet", false, "print nothing when there is nothing new (for cron)"),
		dry:       fs.Bool("dry-run", false, "check and show, write nothing"),
	}
	fs.Var(&f.trust, "trust", "trusted signing key (dbtun-signer/1), may repeat")
	return f
}

// options — ключ загрузки, ключи подписи, ключ клиента и карта для pull и apply.
func (f *pullFlags) options() (pull.Options, error) {
	c, err := upload.Load(*f.up)
	if err != nil {
		return pull.Options{}, err
	}
	signers, err := pinnedSigners()
	if err != nil {
		return pull.Options{}, err
	}
	for _, t := range f.trust {
		s, err := reveal.LoadSigner(t)
		if err != nil {
			return pull.Options{}, err
		}
		signers = append(signers, *s)
	}
	k, err := keys.Load(*f.keyPath)
	if err != nil {
		return pull.Options{}, err
	}
	path := mapPath(*f.keyPath, *f.mp)
	m, err := namemap.Load(path, k.MapKey(), k.ID())
	if err != nil {
		return pull.Options{}, fmt.Errorf("name map %s: %v (pull reveals cards with the map written by pack)", path, err)
	}
	jp := *f.journal
	if jp == "" {
		jp = filepath.Join(filepath.Dir(*f.keyPath), "reveal.log")
	}
	return pull.Options{Upload: c, HTTP: sendOptions(*f.allowHTTP), Key: k, Map: m, Signers: signers, Out: *f.out,
		Journal: jp, DryRun: *f.dry}, nil
}

func cmdPull(args []string) error {
	fs := flag.NewFlagSet("pull", flag.ContinueOnError)
	f := newPullFlags(fs)
	jobsDir := fs.String("jobs-dir", defaultJobs(), "directory for the jobs of targeted collection (dbtun-collect --jobs)")
	jobsOnly := fs.Bool("jobs-only", false, "take only the jobs, not the cards (any upload key)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return fmt.Errorf("pull takes no arguments")
	}
	kitNote.quiet = *f.quiet
	o, err := f.options()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var cardsErr error
	if !*jobsOnly {
		res, err := pull.Run(ctx, o)
		why, noCards := cardsRightMissing(err)
		switch {
		case noCards:
			if !*f.quiet { // ключ без права «карточки» — задания всё равно забираются
				fmt.Printf("cards:   skipped — %s\n", why)
			}
		case err != nil:
			return err
		default:
			cardsErr = printPull(res, o.Key.ID(), *f.quiet, *f.dry, true)
		}
	}
	jres, err := pull.SyncJobs(ctx, o, *jobsDir)
	switch {
	case !*jobsOnly && jobsUnsupported(err):
		if !*f.quiet { // сервис старше 02.12.2026 — заданий не выдаёт
			fmt.Println("jobs:    this service does not give jobs of targeted collection yet")
		}
		return cardsErr
	case err != nil:
		if *jobsOnly {
			return err
		}
		fmt.Printf("jobs:    not taken: %v\n", err)
		return cardsErr
	}
	if err := printJobs(jres, o.Key.ID(), *jobsDir, *f.quiet, *f.dry); err != nil {
		return err
	}
	return cardsErr
}

// cardsRightMissing — сервис не отдал карточки: у ключа загрузки нет права «карточки» (403); задания всё равно берутся.
func cardsRightMissing(err error) (string, bool) {
	var rf *upload.Refused
	if errors.As(err, &rf) && rf.Status == http.StatusForbidden {
		return rf.Detail, true
	}
	return "", false
}

// jobsUnsupported — у сервиса нет пути заданий (старше 02.12.2026): 404 маршрута, не отказ по ключу клиента.
func jobsUnsupported(err error) bool {
	var rf *upload.Refused
	return errors.As(err, &rf) && rf.Status == http.StatusNotFound && rf.Detail == "Not Found"
}

// cmdJob — раскрыть имена в файле задания из веба (dbtun-job/1): псевдонимы параметров — настоящими по карте.
func cmdJob(args []string) error {
	fs := flag.NewFlagSet("job", flag.ContinueOnError)
	out := fs.String("out", "", "write the revealed job here (default: in place of FILE)")
	keyPath := fs.String("key", keys.DefaultPath(), "key file")
	mp := fs.String("map", "", "name map file")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return fmt.Errorf("job needs exactly one FILE (dbtun-j-….json, downloaded in the web)")
	}
	data, err := os.ReadFile(pos[0])
	if err != nil {
		return err
	}
	if len(data) > 64<<10 {
		return fmt.Errorf("%s: larger than 64 KB — not a job file", pos[0])
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var job map[string]any
	if err := dec.Decode(&job); err != nil {
		return fmt.Errorf("%s: %v", pos[0], err)
	}
	id, _ := job["job_id"].(string)
	if f, _ := job["format"].(string); f != "dbtun-job/1" || !regexp.MustCompile(`^j-[0-9a-f]{16}$`).MatchString(id) {
		return fmt.Errorf("%s: not a job of targeted collection (dbtun-job/1)", pos[0])
	}
	k, err := keys.Load(*keyPath)
	if err != nil {
		return err
	}
	path := mapPath(*keyPath, *mp)
	m, err := namemap.Load(path, k.MapKey(), k.ID())
	if err != nil {
		return fmt.Errorf("name map %s: %v (the names are revealed with the map written by pack)", path, err)
	}
	dbms := pull.JobDBMS(job)
	n, err := pull.RevealJob(job, reveal.NewFor(k, m, dbms))
	if err != nil {
		return err
	}
	dst := *out
	if dst == "" {
		dst = pos[0]
	}
	if n > 0 || dst != pos[0] {
		res, err := json.MarshalIndent(job, "", " ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(dst, append(res, '\n'), 0o600); err != nil {
			return err
		}
	}
	coll := "dbtun-collect"
	if dbms == "postgres" {
		coll = "dbtun-collect-pg"
	}
	fmt.Printf("job:     %s — names revealed: %d -> %s (real names — keep it on this server)\n", id, n, dst)
	fmt.Printf("next:    while the SQL runs: %s --job %s --out ~/dbtun/runs --send (or without --send, then pack "+
		"and upload the .age in the web)\n", coll, dst)
	return nil
}

func defaultJobs() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "dbtun-jobs"
	}
	return filepath.Join(home, "dbtun", "jobs")
}

// printJobs — итог забора заданий точечного сбора; refused — ошибка-отказ (код 1).
func printJobs(res []pull.JobOutcome, keyID, dir string, quiet, dry bool) error {
	n := map[pull.JobStatus]int{}
	for _, r := range res {
		n[r.Status]++
	}
	if quiet && n[pull.JobNew]+n[pull.JobRefused] == 0 {
		return nil
	}
	fmt.Printf("jobs:    key_id %s — issued %d: new %d, unchanged %d, collected %d, other databases %d, refused %d; "+
		"removed %d\n", keyID, len(res)-n[pull.JobGone], n[pull.JobNew], n[pull.JobSame], n[pull.JobDone], n[pull.JobOther],
		n[pull.JobRefused], n[pull.JobGone])
	var refused []string
	pgOnly := true
	for _, r := range pull.JobsSorted(res) {
		switch r.Status {
		case pull.JobNew:
			fmt.Printf("new      %s — %d sql_id, snapshot %s, %s -> %s\n", r.ID, r.SQLIDs, r.Snapshot, r.DB, r.Path)
			pgOnly = pgOnly && r.DBMS == "postgres"
		case pull.JobRefused:
			fmt.Printf("refused  %s: %v\n", r.ID, r.Err)
			refused = append(refused, fmt.Sprintf("job %s: %v", r.ID, r.Err))
		}
	}
	if dry {
		fmt.Println("dry run: nothing written")
	} else if n[pull.JobNew] > 0 && !quiet {
		coll := "dbtun-collect"
		if pgOnly {
			coll = "dbtun-collect-pg"
		}
		fmt.Printf("next:    while the SQL runs (its busy hours): %s --jobs %s --send (the connection options as for "+
			"snapshots) — collects each job, sends it and moves it to done/; the same line in cron takes new jobs itself\n",
			coll, dir)
	}
	if len(refused) > 0 {
		return &reveal.Refusal{Reasons: refused}
	}
	return nil
}

// printPull — итог забора; refused — ошибка-отказ (код 1).
func printPull(res []pull.Outcome, keyID string, quiet, dry, hints bool) error {
	n := map[pull.Status]int{}
	for _, r := range res {
		n[r.Status]++
	}
	fresh := n[pull.New] + n[pull.Updated] + n[pull.Refusing]
	if quiet && fresh == 0 {
		return nil
	}
	fmt.Printf("cards:   key_id %s — approved %d: new %d, updated %d, unchanged %d, applied %d, other databases %d, "+
		"refused %d\n", keyID, len(res), n[pull.New], n[pull.Updated], n[pull.Same], n[pull.Done], n[pull.OtherDB],
		n[pull.Refusing])
	var refused []string
	for _, r := range res {
		switch r.Status {
		case pull.New, pull.Updated:
			fmt.Printf("%-8s %s %s — %s (window: %s)\n", r.Status, r.Item.Card, r.Item.Template, r.Title, r.Item.Window)
			if r.Dir != "" {
				fmt.Printf("         -> %s/{check,apply,rollback}.sql, reveal.txt\n", r.Dir)
			}
		case pull.Refusing:
			fmt.Printf("refused  %s %s: %v\n", r.Item.Card, r.Item.Template, r.Err)
			refused = append(refused, fmt.Sprintf("card %s: %v", r.Item.Card, r.Err))
		}
	}
	if dry {
		fmt.Println("dry run: nothing written")
	} else if hints && n[pull.New]+n[pull.Updated] > 0 {
		fmt.Println("next:    read reveal.txt and the scripts; in the window (as written in the script header): " +
			"dbtun-prep run <card> — check.sql (where present), then apply.sql, and the card is marked applied")
		fmt.Println("note:    the scripts contain real names — keep them on this server")
	}
	if len(refused) > 0 {
		return &reveal.Refusal{Reasons: refused}
	}
	return nil
}

// cmdApply — забор карточек и автоприменение одной карточки в окно (apply.conf); без apply.conf — только забор.
func cmdApply(args []string) error {
	if len(args) > 0 && args[0] == "init" {
		return cmdApplyInit(args[1:])
	}
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	confPath := fs.String("conf", apply.DefaultPath(), "auto-apply settings (dbtun-apply/1)")
	f := newPullFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return fmt.Errorf("apply takes no arguments")
	}
	kitNote.quiet = *f.quiet
	conf, cerr := apply.Load(*confPath)
	if cerr != nil && !errors.Is(cerr, os.ErrNotExist) {
		return cerr
	}
	o, err := f.options()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if conf == nil { // автоприменение не включено на этом сервере — только забор
		res, err := pull.Run(ctx, o)
		if err != nil {
			return err
		}
		perr := printPull(res, o.Key.ID(), *f.quiet, *f.dry, true)
		if !*f.quiet {
			fmt.Printf("auto:    off on this server: no %s (see dbtun-prep help, docs: Cards — automatic apply)\n", *confPath)
		}
		return perr
	}
	ao := apply.Options{Pull: o, Conf: conf, DryRun: *f.dry, Runner: apply.Runners{
		Oracle:   apply.SQLPlus{Home: conf.OracleHome, SID: conf.OracleSID, Password: os.Getenv("DBTUN_PASSWORD")},
		Postgres: apply.Psql{Bin: conf.PGBin}}}
	rep, err := apply.Run(ctx, ao)
	if err != nil {
		return err
	}
	perr := printPull(rep.Pulled, o.Key.ID(), *f.quiet, *f.dry, false)
	a := rep.Attempt
	if *f.quiet && a == nil && rep.Resent == 0 {
		return perr
	}
	if rep.Resent > 0 {
		fmt.Printf("auto:    sent %d earlier result(s) to the service\n", rep.Resent)
	}
	clock := func(t time.Time) string { return t.Format("Mon 2006-01-02 15:04") }
	switch {
	case rep.OrgOff:
		fmt.Println("auto:    off in the organization: the admin enables it on the Organization page of the service")
	case rep.WindowEnd.IsZero():
		if rep.Next.IsZero() {
			fmt.Println("auto:    no window ahead in", conf.Path)
		} else {
			fmt.Printf("auto:    outside the windows; next window starts %s%s\n", clock(rep.Next), zoneNote(conf))
		}
	case rep.Used != nil:
		fmt.Printf("auto:    window until %s already used: card %s — %s\n", rep.WindowEnd.Format("15:04"), rep.Used.Card,
			rep.Used.Status)
	case rep.Busy:
		fmt.Println("auto:    another dbtun-prep apply is running")
	case rep.TooLate:
		fmt.Printf("auto:    less than %s left in the window (until %s): nothing started\n", apply.Margin,
			rep.WindowEnd.Format("15:04"))
	case len(rep.Candidates) == 0:
		fmt.Printf("auto:    window until %s: nothing to apply\n", rep.WindowEnd.Format("15:04"))
	case *f.dry:
		fmt.Printf("auto:    window until %s; would apply %s %s (%s)\n", rep.WindowEnd.Format("15:04"),
			rep.Candidates[0].Card, rep.Candidates[0].Template, ao.Describe(rep.Candidates[0]))
	}
	if (!*f.quiet || *f.dry) && !rep.OrgOff && a == nil {
		printQueue(rep, conf, clock)
	}
	if !*f.quiet || *f.dry {
		for _, s := range rep.Skipped {
			fmt.Printf("skip     %s %s: %s\n", s.Item.Card, s.Item.Template, s.Reason)
		}
	}
	if a == nil {
		return perr
	}
	it := rep.Candidates[0]
	fmt.Printf("apply    %s %s (%s, snapshot %s)\n", a.Card, a.Template, ao.Describe(it), a.Snapshot)
	sent := "reported to the service"
	if !a.Reported {
		sent = "NOT reported yet (service unreachable) — the next run sends it"
	}
	switch a.Status {
	case apply.Applied:
		fmt.Printf("applied  check.sql and apply.sql passed; %s, the card is marked applied\n", sent)
	case apply.Stopped:
		fmt.Printf("stopped  guard %s at %s.sql: the script stopped itself; %s\n", a.Code, a.Step, sent)
	case apply.Refused:
		fmt.Printf("refused  nothing was run: %s; %s\n", a.Logs, sent)
	default:
		fmt.Printf("failed   %s at %s.sql: stopped, nothing rolled back; %s\n", orDash(a.Code), a.Step, sent)
	}
	if a.Status != apply.Refused {
		fmt.Printf("logs:    %s (real names — keep them on this server)\n", a.Logs)
	}
	if a.Status != apply.Applied {
		fmt.Println("next:    read the logs; the card is not retried automatically until it is approved again")
		return &reveal.Refusal{Reasons: []string{fmt.Sprintf("card %s: automatic apply %s", a.Card, a.Status)}}
	}
	return perr
}

func orDash(s string) string {
	if s == "" {
		return "error"
	}
	return s
}

// cmdApplied — отметить забранную карточку применённой в сервисе (эффект посчитает следующий снимок).
func cmdApplied(args []string) error {
	fs := flag.NewFlagSet("applied", flag.ContinueOnError)
	at := fs.String("at", "", "when it was applied: ISO 8601 or \"YYYY-MM-DD HH:MM\" local time (default: now)")
	sid := fs.String("snapshot", "", "snapshot of the card (default: from DIR/pulled.json)")
	out := fs.String("out", defaultCards(), "directory of pulled cards")
	up := fs.String("upload", upload.DefaultPath(), "upload key file (dbtun-upload/1) with the cards right")
	allowHTTP := fs.Bool("allow-http", false, "allow an http service address (development stand only)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return fmt.Errorf("applied needs exactly one CARD")
	}
	when, err := isoTime(*at)
	if err != nil {
		return err
	}
	snapshot := *sid
	if snapshot == "" {
		if snapshot, err = pull.Snapshot(*out, pos[0]); err != nil {
			return err
		}
	}
	c, err := upload.Load(*up)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	got, err := pull.MarkApplied(ctx, c, snapshot, pos[0], when, "", sendOptions(*allowHTTP))
	if err != nil {
		return err
	}
	fmt.Printf("applied: card %s (snapshot %s) marked applied at %s — the next snapshot of this database shows the "+
		"effect\n", pos[0], snapshot, got)
	return nil
}

// cmdUpdate — обновить комплект программ, в котором стоит этот dbtun-prep (или --prefix), с сервиса или из архива.
func cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	check := fs.Bool("check", false, "only tell whether a newer kit is available (its signature is checked)")
	ver := fs.String("version", "", "install this kit version (an older one too: roll back)")
	from := fs.String("from", "", "offline kit: dbtun-kit-<version>-<platform>.tar.gz or its unpacked directory")
	service := fs.String("service", "", "dbtun service address (default: from the upload key, then PREFIX/current/SERVICE)")
	up := fs.String("upload", upload.DefaultPath(), "upload key file: only its service address is used")
	keyPath := fs.String("key", keys.DefaultPath(), "client key: the kit must be signed by a key of its region")
	prefix := fs.String("prefix", "", "kit installation directory (default: where this dbtun-prep is installed)")
	keep := fs.Int("keep", update.DefaultKeep, "kit versions to keep in PREFIX/kit (0: all)")
	force := fs.Bool("force", false, "install again even if this version is installed")
	allowHTTP := fs.Bool("allow-http", false, "allow an http service address (development stand only)")
	quiet := fs.Bool("quiet", false, "print nothing when the kit is up to date (for cron)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return fmt.Errorf("update takes no arguments (an offline kit: --from FILE)")
	}
	if *keep < 0 {
		return fmt.Errorf("--keep N: 0 or more")
	}
	pfx := *prefix
	if pfx == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if pfx, err = update.Locate(exe); err != nil {
			return err
		}
	} else if pfx, err = filepath.Abs(pfx); err != nil {
		return err
	}
	platform, err := update.Platform()
	if err != nil {
		return err
	}
	svc, svcFrom := strings.TrimRight(*service, "/"), "--service"
	if svc == "" && *from == "" {
		if c, err := upload.Load(*up); err == nil {
			svc, svcFrom = c.Service, "the upload key"
		} else if b, err := os.ReadFile(filepath.Join(pfx, "current", update.ServiceFile)); err == nil {
			svc, svcFrom = strings.TrimSpace(string(b)), "the installed kit"
		}
	}
	clientRegion := ""
	if k, err := keys.Load(*keyPath); err == nil {
		clientRegion = k.Region
	} else if _, serr := os.Stat(*keyPath); serr == nil {
		return err
	}
	ks, err := region.All()
	if err != nil {
		return err
	}
	signers := make([]update.Signer, 0, len(ks))
	for _, k := range ks {
		signers = append(signers, update.Signer{ID: k.Signer.ID, Name: k.Name, Region: k.Region, Pub: k.SignerKey()})
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	res, err := update.Run(ctx, update.Options{Prefix: pfx, Service: svc, From: *from, AllowHTTP: *allowHTTP,
		Version: *ver, Platform: platform, Self: version, Signers: signers, Region: clientRegion, Keep: *keep, Check: *check,
		Force: *force, UserAgent: "dbtun-prep/" + version})
	if err != nil {
		return err
	}
	where := res.Source
	if *from == "" {
		where = fmt.Sprintf("service %s (address from %s)", res.Source, svcFrom)
	}
	installed := orNone(res.Installed)
	switch res.Action {
	case update.UpToDate:
		if !*quiet {
			fmt.Printf("kit:     %s in %s is up to date — %s\n", res.Installed, pfx, where)
		}
	case update.Ahead:
		if !*quiet {
			fmt.Printf("kit:     installed %s is newer than %s offered by %s — nothing to do (roll back: --version %s)\n",
				installed, res.Version, where, res.Version)
		}
	case update.Available:
		fmt.Printf("kit:     %s is available (installed: %s) — %s\n", res.Version, installed, where)
		fmt.Printf("         signature: valid (region key %s, built into this dbtun-prep); collector oracle %s%s\n",
			res.Signer, res.Collector, map[bool]string{true: ", postgres " + res.Collector}[res.Postgres])
		fmt.Println("next:    dbtun-prep update" + strings.Join(updateArgs(*from, *ver, *service, *allowHTTP), ""))
	case update.Updated:
		fmt.Printf("updated: kit %s -> %s in %s\n  from %s\n", installed, res.Version, pfx, where)
		fmt.Printf("  dbtun-prep %s, %s; collector oracle %s%s\n", res.Version, platform, res.Collector,
			map[bool]string{true: ", postgres " + res.Collector}[res.Postgres])
		fmt.Printf("  signature: valid (region key %s, built into this dbtun-prep); files match SHA256SUMS\n", res.Signer)
		if len(res.Kept) > 0 {
			fmt.Printf("  previous versions kept: %s (roll back: dbtun-prep update --version %s, or ln -sfn kit/%s %s)\n",
				strings.Join(res.Kept, " "), res.Kept[0], res.Kept[0], filepath.Join(pfx, "current"))
		}
		if len(res.Removed) > 0 {
			fmt.Printf("  removed old versions: %s (--keep %d)\n", strings.Join(res.Removed, " "), *keep)
		}
		fmt.Println("  the client key, the name map, the upload key, apply.conf and cron are unchanged; " +
			"cron jobs run the new version from their next start")
	}
	return nil
}

func updateArgs(from, ver, service string, allowHTTP bool) []string {
	var out []string
	if from != "" {
		out = append(out, " --from "+from)
	}
	if ver != "" {
		out = append(out, " --version "+ver)
	}
	if service != "" {
		out = append(out, " --service "+service)
	}
	if allowHTTP {
		out = append(out, " --allow-http")
	}
	return out
}

// isoTime — время для сервиса: ISO 8601 как есть, «YYYY-MM-DD HH:MM[:SS]» — местное время этой машины.
func isoTime(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Now().UTC().Format(time.RFC3339), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.UTC().Format(time.RFC3339), nil
		}
	}
	return "", fmt.Errorf("--at %q: ISO 8601 (2026-11-20T10:00:00Z) or local \"2026-11-20 13:00\"", s)
}

func orNone(s string) string {
	if s == "" {
		return "not set"
	}
	return s
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func cmdValues(args []string) error {
	fs := flag.NewFlagSet("values", flag.ContinueOnError)
	keyPath := fs.String("key", keys.DefaultPath(), "key file")
	mp := fs.String("map", "", "name map file")
	dry := fs.Bool("dry-run", false, "do not save the map")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return fmt.Errorf("values needs exactly one input file")
	}
	k, err := keys.Load(*keyPath)
	if err != nil {
		return err
	}
	f, err := os.Open(pos[0])
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(os.Stdout)
	n, err := prep.Values(prep.ValuesOptions{Key: k, MapPath: mapPath(*keyPath, *mp), DryRun: *dry}, f, w)
	if err != nil {
		return err
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "values: %d\n", n)
	return nil
}

// pinnedSigners — ключи подписи регионов, закреплённые в сборке (боевые; в сборке devkeys — и разработки).
func pinnedSigners() ([]reveal.Signer, error) {
	ks, err := region.All()
	if err != nil {
		return nil, err
	}
	out := append([]reveal.Signer(nil), reveal.Pinned...)
	for _, k := range ks {
		out = append(out, reveal.Signer{ID: k.Signer.ID, Region: k.Region, Pub: k.SignerKey()})
	}
	return out, nil
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func cmdReveal(args []string) error {
	fs := flag.NewFlagSet("reveal", flag.ContinueOnError)
	out := fs.String("out", ".", "parent directory for <card>/")
	keyPath := fs.String("key", keys.DefaultPath(), "key file")
	mp := fs.String("map", "", "name map file")
	approved := fs.String("approved", "", "sha256 approved in the service (at least 12 hex characters)")
	journal := fs.String("journal", "", "reveal journal (default: reveal.log next to the key)")
	dry := fs.Bool("dry-run", false, "check and show, write nothing")
	var trust multi
	fs.Var(&trust, "trust", "trusted signing key (dbtun-signer/1), may repeat")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return fmt.Errorf("reveal needs exactly one card file")
	}
	signers, err := pinnedSigners()
	if err != nil {
		return err
	}
	for _, t := range trust {
		s, err := reveal.LoadSigner(t)
		if err != nil {
			return err
		}
		signers = append(signers, *s)
	}
	data, err := os.ReadFile(pos[0])
	if err != nil {
		return err
	}
	k, err := keys.Load(*keyPath)
	if err != nil {
		return err
	}
	if sealed.Is(data) { // карточка зашифрована сервисом на ключ клиента
		priv, err := k.X25519()
		if err != nil {
			return err
		}
		if data, err = sealed.Open(priv, data); err != nil {
			return &reveal.Refusal{Reasons: []string{err.Error()}}
		}
	}
	card, signer, err := reveal.Open(data, signers)
	if err != nil {
		return err
	}
	path := mapPath(*keyPath, *mp)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("name map %s: %v (reveal needs the map written by pack with this key)", path, err)
	}
	m, err := namemap.Load(path, k.MapKey(), k.ID())
	if err != nil {
		return err
	}
	res, err := reveal.RevealCard(card, signer, k, m, *approved)
	if err != nil {
		return err
	}
	fmt.Printf("card:     %s %s - %s\n", card.Card, card.Template, res.Title)
	fmt.Printf("signed:   %s (region %s), key_id %s - ok\n", signer.ID, signer.Region, card.Client.KeyID)
	fmt.Printf("approval: %s\n", res.SHA256)
	fmt.Printf("names:    %d revealed\n", len(res.Uses))
	for _, u := range res.Uses {
		fmt.Printf("  %-16s %s\n", u.Pseudonym, u.Name)
	}
	for _, w := range res.Warnings {
		fmt.Printf("note: %s\n", w)
	}
	if *dry {
		fmt.Println("dry run: nothing written")
		return nil
	}
	dir, err := res.Write(*out)
	if err != nil {
		return err
	}
	jp := *journal
	if jp == "" {
		jp = filepath.Join(filepath.Dir(*keyPath), "reveal.log")
	}
	if err := res.Journal(jp, dir); err != nil {
		return fmt.Errorf("journal %s: %v", jp, err)
	}
	fmt.Printf("written:  %s/{%s}.sql, reveal.txt (real names: keep on this server)\n", dir,
		strings.Join(present(res), ","))
	fmt.Printf("journal:  %s\n", jp)
	// вывод — и на экран, и в журнал (tee): результат проверки и применения виден сразу (с 0.1.50)
	run := func(n string) string {
		return fmt.Sprintf("sqlplus -s / as sysdba @%s/%s.sql </dev/null 2>&1 | tee %s.log", dir, n, n)
	}
	if res.Card.Target.DBMS == "postgres" { // от postgres на сервере базы, в базе карточки
		run = func(n string) string {
			return fmt.Sprintf("psql -X -v ON_ERROR_STOP=1 -d %s -f %s/%s.sql 2>&1 | tee %s.log", shellWord(res.Database),
				dir, n, n)
		}
	}
	// с 0.1.53 — dbtun-prep run: тот же запуск и отметка применения в сервисе без веба
	fmt.Printf("next:     dbtun-prep run %s   (check.sql if present, then apply.sql; the service marks the card applied)\n",
		shellWord(dir))
	if _, ok := res.Files["check"]; ok {
		fmt.Printf("or:       %s, then %s; then mark it applied in the web\n", run("check"), run("apply"))
	} else {
		fmt.Printf("or:       %s   (no separate check.sql: the first steps of apply.sql show the state); then mark it "+
			"applied in the web\n", run("apply"))
	}
	return nil
}

// cmdOpen — расшифровать отчёт или карточку, зашифрованные сервисом на ключ клиента; --reveal — имена в тексте.
func cmdOpen(args []string) error {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	out := fs.String("out", "", "output file (default: FILE without .sealed)")
	keyPath := fs.String("key", keys.DefaultPath(), "key file")
	mp := fs.String("map", "", "name map file")
	rv := fs.Bool("reveal", false, "replace pseudonyms with real names (the result stays on this machine)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return fmt.Errorf("open needs exactly one file")
	}
	data, err := os.ReadFile(pos[0])
	if err != nil {
		return err
	}
	k, err := keys.Load(*keyPath)
	if err != nil {
		return err
	}
	priv, err := k.X25519()
	if err != nil {
		return err
	}
	plain, err := sealed.Open(priv, data)
	if err != nil {
		return &reveal.Refusal{Reasons: []string{err.Error()}}
	}
	n := 0
	if *rv {
		m, err := namemap.Load(mapPath(*keyPath, *mp), k.MapKey(), k.ID())
		if err != nil {
			return err
		}
		r := reveal.New(k, m)
		plain = []byte(r.Reveal(filepath.Base(pos[0]), string(plain), reveal.Text))
		if err := r.Err(); err != nil {
			return err
		}
		n = len(r.Uses())
	}
	dst := *out
	if dst == "" {
		dst = strings.TrimSuffix(pos[0], ".sealed")
		if dst == pos[0] {
			dst += ".open"
		}
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(plain); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Printf("opened:  %s (%d bytes)\n", dst, len(plain))
	if *rv {
		fmt.Printf("names:   %d revealed (real names: keep on this machine)\n", n)
	}
	return nil
}

func present(res *reveal.Result) []string {
	var out []string
	for _, n := range reveal.FileNames {
		if _, ok := res.Files[n]; ok {
			out = append(out, n)
		}
	}
	return out
}

func sumMap(m map[string]int) int {
	s := 0
	for _, v := range m {
		s += v
	}
	return s
}

func cmdMap(args []string) error {
	fs := flag.NewFlagSet("map", flag.ContinueOnError)
	keyPath := fs.String("key", keys.DefaultPath(), "key file")
	mpFlag := fs.String("map", "", "name map file")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("map stats | map merge OTHER_MAP")
	}
	k, err := keys.Load(*keyPath)
	if err != nil {
		return err
	}
	path := mapPath(*keyPath, *mpFlag)
	m, err := namemap.Load(path, k.MapKey(), k.ID())
	if err != nil {
		return err
	}
	switch pos[0] {
	case "stats":
		byKind := map[string]int{}
		byNS := map[string]int{}
		for _, e := range m.Entries {
			byNS[e.NS]++
			for _, kd := range e.Kinds {
				byKind[kd]++
			}
		}
		fmt.Printf("map %s: %d entries, key_id %s\n", path, len(m.Entries), k.ID())
		printCounts("by namespace", byNS)
		printCounts("by kind", byKind)
	case "merge":
		if len(pos) != 2 {
			return fmt.Errorf("map merge OTHER_MAP")
		}
		other, err := namemap.Load(pos[1], k.MapKey(), k.ID())
		if err != nil {
			return err
		}
		before := len(m.Entries)
		conflicts := m.Merge(other)
		if err := m.Save(path, k.MapKey(), k.ID()); err != nil {
			return err
		}
		fmt.Printf("merged: %d new entries, %d conflicts\n", len(m.Entries)-before, len(conflicts))
		for _, c := range conflicts {
			fmt.Printf("  conflict: body %s\n", c)
		}
	default:
		return fmt.Errorf("unknown map command %q", pos[0])
	}
	return nil
}

func printCounts(title string, m map[string]int) {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	fmt.Printf("  %s:", title)
	for _, k := range ks {
		fmt.Printf(" %s=%d", k, m[k])
	}
	fmt.Println()
}

// shellWord — слово для командной строки sh: как есть, если в нём только безопасные знаки, иначе в '…'.
func shellWord(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r == '_' || r == '-' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// printQueue — очередь автоприменения (с 0.1.51): карточки по порядку одобрения, по одной на окно, с ориентировочным
// началом каждой. Оценка — если cron запускает apply в каждом окне; неудачная попытка занимает своё окно.
func printQueue(rep *apply.Report, conf *apply.Conf, clock func(time.Time) string) {
	if len(rep.Candidates) == 0 {
		fmt.Println("queue:   empty — no approved card of this server is eligible for automatic apply")
		return
	}
	fmt.Printf("queue:   %d card(s) for automatic apply, one per window (estimate: cron runs apply in every window)%s\n",
		len(rep.Candidates), map[bool]string{true: "; times" + zoneNote(conf)}[conf.TZ != ""])
	loc := conf.Location()
	for i, it := range rep.Candidates {
		approved := it.ApprovedAt
		if t, err := time.Parse(time.RFC3339, it.ApprovedAt); err == nil {
			approved = t.In(loc).Format("2006-01-02 15:04")
		}
		when := "no window ahead in " + conf.Path
		if i < len(rep.Queue) {
			when = clock(rep.Queue[i])
			if i == 0 && rep.QueueNow {
				when = "now (window until " + rep.WindowEnd.Format("15:04") + ")"
			}
		}
		fmt.Printf("  %d. %s %-24s approved %s — %s\n", i+1, it.Card, it.Template, approved, when)
	}
}

// findCardDir — каталог раскрытой карточки: путь к каталогу; <--out>/<карточка>; ./<карточка>, затем каталог забора
// (~/dbtun/cards) и последний каталог этой карточки в журнале раскрытий.
func findCardDir(arg, out, journal string) (string, error) {
	ok := func(d string) bool {
		st, err := os.Stat(filepath.Join(d, "apply.sql"))
		return err == nil && st.Mode().IsRegular()
	}
	if ok(arg) {
		return arg, nil
	}
	cands := []string{}
	if out != "" {
		cands = append(cands, filepath.Join(out, arg))
	} else {
		cands = append(cands, arg, filepath.Join(defaultCards(), arg))
		if data, err := os.ReadFile(journal); err == nil { // reveal.log: строка на раскрытие, последняя — свежая
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			for i := len(lines) - 1; i >= 0; i-- {
				var e struct {
					Card string `json:"card"`
					Out  string `json:"out"`
				}
				if json.Unmarshal([]byte(lines[i]), &e) == nil && e.Card == arg && e.Out != "" {
					cands = append(cands, e.Out)
					break
				}
			}
		}
	}
	for _, d := range cands {
		if ok(d) {
			return d, nil
		}
	}
	return "", fmt.Errorf("card %s: no revealed scripts (apply.sql) in %s — reveal it first (dbtun-prep reveal "+
		"CARD.json, or dbtun-prep pull), or give the directory", arg, strings.Join(cands, ", "))
}

// cmdRun — запустить скрипты раскрытой карточки (check.sql, затем apply.sql) и отметить её применённой в сервисе.
func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	out := fs.String("out", "", "parent directory of <card>/ (default: ./<card>, then ~/dbtun/cards, then the reveal journal)")
	confPath := fs.String("conf", apply.DefaultPath(), "apply.conf: its db or pg line for this database, if any, is used")
	connect := fs.String("connect", "", "Oracle: '/ as sysdba' (default), '/@alias' or user@alias (DBTUN_PASSWORD); "+
		"PostgreSQL: libpq key=value without dbname and password")
	docker := fs.String("docker", "", "the database runs in this Docker container: scripts run inside it")
	podman := fs.String("podman", "", "the same for Podman")
	execUser := fs.String("exec-user", "", "the database OS user in the container (default: oracle or postgres)")
	keyPath := fs.String("key", keys.DefaultPath(), "key file")
	mp := fs.String("map", "", "name map file")
	up := fs.String("upload", upload.DefaultPath(), "upload key file (dbtun-upload/1): with the cards right the card "+
		"is marked applied at once")
	allowHTTP := fs.Bool("allow-http", false, "allow an http service address (development stand only)")
	noReport := fs.Bool("no-report", false, "do not tell the service now (the next snapshot still carries the mark)")
	dry := fs.Bool("dry-run", false, "show what would run, run nothing")
	back := fs.Bool("rollback", false, "run rollback.sql of the card (approved together with it) instead of check.sql "+
		"and apply.sql, and mark the card rolled back in the service")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return fmt.Errorf("run needs exactly one CARD (number or directory)")
	}
	if *docker != "" && *podman != "" {
		return fmt.Errorf("--docker or --podman, not both")
	}
	keyDir := filepath.Dir(*keyPath)
	dir, err := findCardDir(pos[0], *out, filepath.Join(keyDir, "reveal.log"))
	if err != nil {
		return err
	}
	info, err := reveal.ReadInfo(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s has no %s (revealed by dbtun-prep before 0.1.53): reveal the card again "+
				"(a card taken by pull: run dbtun-prep pull, it takes such cards again)", dir, reveal.InfoFile)
		}
		return err
	}
	k, err := keys.Load(*keyPath)
	if err != nil {
		return err
	}
	if info.KeyID != k.ID() {
		return &reveal.Refusal{Reasons: []string{fmt.Sprintf("the card is for key_id %s, the local key is %s",
			info.KeyID, k.ID())}}
	}
	path := mapPath(*keyPath, *mp)
	m, err := namemap.Load(path, k.MapKey(), k.ID())
	if err != nil {
		return fmt.Errorf("name map %s: %v (run reveals the database of the card with the map written by pack)", path, err)
	}
	dbms := apply.Oracle
	if info.DBMS == apply.Postgres {
		dbms = apply.Postgres
	}
	r := reveal.NewFor(k, m, dbms)
	dbid := r.Reveal("dbid", info.DBID, reveal.Text)
	pdb := r.Reveal("container", info.Container, reveal.Text)
	database := r.Reveal("database", info.Database, reveal.Text)
	if err := r.Err(); err != nil {
		return err
	}
	conf, cerr := apply.Load(*confPath)
	if cerr != nil && !errors.Is(cerr, os.ErrNotExist) {
		return cerr
	}
	var ex *apply.Exec
	switch {
	case *docker != "":
		ex = &apply.Exec{Runtime: "docker", Name: *docker, User: *execUser}
	case *podman != "":
		ex = &apply.Exec{Runtime: "podman", Name: *podman, User: *execUser}
	case *execUser != "":
		return fmt.Errorf("--exec-user goes with --docker or --podman")
	}
	db, from, err := apply.ManualDB(conf, dbms, dbid, pdb, *connect, ex)
	if err != nil {
		return err
	}
	if dbms == apply.Postgres {
		db.Database = database
	}
	snapshot := info.Snapshot
	if snapshot == "" { // файл карточки старше 30.11.2026: снимок — из pulled.json, если карточку забирал pull
		snapshot, _ = pull.Snapshot(filepath.Dir(dir), info.Card)
	}
	fmt.Printf("card:    %s %s, approval %s (%s)\n", info.Card, info.Template, short(info.SHA256), dir)
	fmt.Printf("db:      %s\n", describeRunDB(db, from, dbid, pdb, conf))
	steps := []string{"apply.sql"}
	if _, err := os.Stat(filepath.Join(dir, "check.sql")); err == nil {
		steps = []string{"check.sql", "apply.sql"}
	}
	mark := "applied"
	if *back {
		steps, mark = []string{"rollback.sql"}, "rolled back"
		if _, err := os.Stat(filepath.Join(dir, "rollback.sql")); err != nil {
			return fmt.Errorf("%s has no rollback.sql: reveal the card again (dbtun-prep reveal or pull)", dir)
		}
	}
	if *dry {
		fmt.Printf("would run: %s; then mark the card %s in the service\n", strings.Join(steps, ", then "), mark)
		fmt.Println("dry run: nothing run")
		return nil
	}
	var home, sid, pgBin string
	if conf != nil && from == "conf" {
		home, sid, pgBin = conf.OracleHome, conf.OracleSID, conf.PGBin
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	runsPath := filepath.Join(keyDir, apply.RunsFile)
	runs, lerr := apply.LoadRuns(runsPath)
	if lerr != nil {
		fmt.Fprintf(os.Stderr, "note: %v — the run journal is started anew\n", lerr)
	}
	if *back && !appliedHere(runs, info.Card) {
		fmt.Println("note:    no applied run of this card in the run journal on this server — rolling back anyway")
	}
	res := apply.RunManual(ctx, apply.ManualOptions{Dir: dir, Info: *info, DB: db, Rollback: *back,
		Runner: apply.Runners{
			Oracle:   apply.SQLPlus{Home: home, SID: sid, Password: os.Getenv("DBTUN_PASSWORD"), Echo: os.Stdout},
			Postgres: apply.Psql{Bin: pgBin, Echo: os.Stdout}},
		Step: func(step, script string) { fmt.Printf("--- %s: %s\n", step, script) }})
	res.Snapshot = snapshot
	idx := len(runs)
	runs = append(runs, res)
	save := func() error {
		if err := apply.SaveRuns(runsPath, runs); err != nil {
			return fmt.Errorf("run journal %s: %v", runsPath, err)
		}
		return nil
	}
	switch res.Status {
	case apply.Stopped:
		fmt.Printf("stopped  guard %s at %s.sql: the script stopped itself, the database is not changed\n", res.Code,
			res.Step)
	case apply.Failed:
		if *back {
			fmt.Printf("failed   %s at rollback.sql: stopped — read the log, the database may be half rolled back\n",
				orDash(res.Code))
		} else {
			fmt.Printf("failed   %s at %s.sql: stopped, nothing rolled back — read the log; rollback.sql is next to it\n",
				orDash(res.Code), res.Step)
		}
	}
	if res.Status != apply.Applied && res.Status != apply.RolledBack {
		if err := save(); err != nil {
			return err
		}
		fmt.Printf("logs:    %s (real names — keep them on this server)\n", res.Logs)
		return &reveal.Refusal{Reasons: []string{fmt.Sprintf("card %s: %s", res.Card, res.Status)}}
	}
	if *back {
		fmt.Printf("rolled back  rollback.sql passed; started %s\n", res.Started)
	} else {
		fmt.Printf("applied  %s passed; apply.sql started %s\n", strings.Join(steps, " and "), res.Started)
	}
	fmt.Printf("logs:    %s (real names — keep them on this server)\n", res.Logs)
	later := "the next snapshot packed on this server carries the mark (dbtun-prep pack), the service marks the " +
		"card " + mark + " when it is uploaded"
	switch {
	case *noReport:
		fmt.Printf("service: not told now (--no-report): %s\n", later)
	case snapshot == "":
		fmt.Printf("service: the card file names no snapshot (issued before 30.11.2026): %s\n", later)
	default:
		c, err := upload.Load(*up)
		if err != nil {
			fmt.Printf("service: no upload key here (%v): %s\n", err, later)
			break
		}
		var got string
		if *back {
			got, err = pull.MarkRolledBack(ctx, c, snapshot, info.Card, res.Started, sendOptions(*allowHTTP))
		} else {
			got, err = pull.MarkApplied(ctx, c, snapshot, info.Card, res.Started, "run", sendOptions(*allowHTTP))
		}
		switch {
		case err == nil && *back:
			runs[idx].Reported, runs[idx].Via = true, "run"
			fmt.Printf("service: card %s marked rolled back at %s — its effect is no longer counted\n", info.Card, got)
		case err == nil:
			runs[idx].Reported, runs[idx].Via = true, "run"
			fmt.Printf("service: card %s marked applied at %s — the next snapshot of this database shows the effect\n",
				info.Card, got)
		case upload.IsRefusal(err):
			fmt.Printf("service: not marked now (%v): %s\n", err, later)
		default:
			fmt.Printf("service: unreachable (%v): %s\n", err, later)
		}
	}
	return save()
}

// appliedHere — в журнале запусков этого сервера есть применение карточки (откат без него — с пометкой).
func appliedHere(runs []apply.ManualRun, card string) bool {
	for _, r := range runs {
		if r.Card == card && r.Status == apply.Applied {
			return true
		}
	}
	return false
}

func short(h string) string {
	if len(h) > 16 {
		return h[:16]
	}
	return h
}

// describeRunDB — чем run подключится: строка вывода db:.
func describeRunDB(db apply.DB, from, dbid, pdb string, conf *apply.Conf) string {
	what := "Oracle DBID " + dbid
	if pdb != "" && pdb != "CDB$ROOT" {
		what += ", " + strings.ToUpper(pdb)
	}
	conn := db.Connect
	if db.DBMS == apply.Postgres {
		what = "PostgreSQL, system identifier " + dbid + ", database " + db.Database
		if conn == "" {
			conn = "psql by the default socket"
		}
	} else if conn == "/ as sysdba" {
		conn += " (ORACLE_SID and ORACLE_HOME of this shell)"
	}
	if db.Exec != nil {
		conn += fmt.Sprintf(", inside %s container %s as %s", db.Exec.Runtime, db.Exec.Name, db.Exec.User)
	}
	switch from {
	case "conf":
		conn += " — as in " + conf.Path
	case "flags":
		conn += " — from the command line"
	}
	return what + ": " + conn
}
