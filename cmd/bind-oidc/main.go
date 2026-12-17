// Command bind-oidc links a Pocket ID (issuer, subject) to an existing Opus user id.
// Does not auto-merge by email. Review dry-run output before applying.
//
//	go run ./cmd/bind-oidc -database-url-file /run/secrets/database-url -user-id ada -subject <pocket-id-sub> -dry-run
//	go run ./cmd/bind-oidc -database-url-file /run/secrets/database-url -user-id ada -subject <pocket-id-sub>
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"opus/internal/inventory"
)

func main() {
	dbPath := flag.String("database-url-file", "", "file containing the PostgreSQL connection URL")
	userID := flag.String("user-id", "", "existing Opus user id")
	subject := flag.String("subject", "", "Pocket ID subject (access-token sub)")
	issuer := flag.String("issuer", os.Getenv("OPUS_OIDC_ISSUER"), "OIDC issuer (or OPUS_OIDC_ISSUER)")
	dryRun := flag.Bool("dry-run", false, "print the planned bind without writing")
	flag.Parse()

	if strings.TrimSpace(*userID) == "" || strings.TrimSpace(*subject) == "" || strings.TrimSpace(*issuer) == "" {
		fmt.Fprintln(os.Stderr, "error: -user-id, -subject, and -issuer (or OPUS_OIDC_ISSUER) are required")
		os.Exit(2)
	}

	iss := strings.TrimRight(strings.TrimSpace(*issuer), "/")
	sub := strings.TrimSpace(*subject)
	uid := strings.TrimSpace(*userID)

	plan := map[string]any{
		"issuer":  iss,
		"subject": sub,
		"user_id": uid,
		"dry_run": *dryRun,
	}

	databaseURL, err := inventory.ReadConnectionFile(*dbPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if *dryRun {
		os.Exit(dryRunBind(databaseURL, plan, iss, sub, uid))
	}

	store, err := inventory.Open(databaseURL, os.TempDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: open database: %v\n", err)
		os.Exit(1)
	}
	code := applyBind(store, plan, iss, sub, uid)
	store.Close()
	os.Exit(code)
}

func dryRunBind(dbPath string, plan map[string]any, iss, sub, uid string) int {
	store, err := inventory.OpenReadOnly(dbPath)
	if err != nil {
		plan["action"] = "error_database_unavailable"
		plan["error"] = err.Error()
		printJSON(plan)
		return 1
	}
	defer store.Close()

	needed, err := store.OIDCMigrationRequired()
	if err != nil {
		plan["action"] = "error_schema"
		plan["error"] = err.Error()
		printJSON(plan)
		return 1
	}
	if needed {
		version, _ := store.SchemaVersion()
		plan["action"] = "migration_required"
		plan["schema_version"] = version
		plan["detail"] = "run without -dry-run (or migrate via opus server Open) so oidc_identities exists, then re-run dry-run"
		printJSON(plan)
		return 1
	}

	return reportBindPlan(store, plan, iss, sub, uid, true)
}

func applyBind(store *inventory.Store, plan map[string]any, iss, sub, uid string) int {
	code := reportBindPlan(store, plan, iss, sub, uid, false)
	if code != 0 {
		return code
	}
	if plan["action"] == "noop_already_bound" {
		return 0
	}
	if err := store.BindOIDCIdentity(iss, sub, uid); err != nil {
		fmt.Fprintf(os.Stderr, "error: bind: %v\n", err)
		return 1
	}
	printJSON(map[string]any{"status": "bound", "issuer": iss, "subject": sub, "user_id": uid})
	return 0
}

func reportBindPlan(store *inventory.Store, plan map[string]any, iss, sub, uid string, dryRun bool) int {
	existingUser, ok, err := store.LookupOIDCIdentity(iss, sub)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: lookup: %v\n", err)
		return 1
	}
	if ok {
		if existingUser == uid {
			plan["action"] = "noop_already_bound"
			printJSON(plan)
			return 0
		}
		plan["action"] = "conflict_subject_bound_to_other_user"
		plan["existing_user_id"] = existingUser
		printJSON(plan)
		return 1
	}

	rows, err := store.DB().Query(`SELECT subject FROM oidc_identities WHERE issuer = $1 AND user_id = $2`, iss, uid)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: lookup user: %v\n", err)
		return 1
	}
	defer rows.Close()
	if rows.Next() {
		var existingSubject string
		if err := rows.Scan(&existingSubject); err != nil {
			fmt.Fprintf(os.Stderr, "error: scan: %v\n", err)
			return 1
		}
		plan["action"] = "conflict_user_already_has_subject"
		plan["existing_subject"] = existingSubject
		printJSON(plan)
		return 1
	}

	if err := rows.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "error: identity lookup failed")
		return 1
	}
	plan["action"] = "insert"
	printJSON(plan)
	if dryRun {
		return 0
	}
	return 0
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
