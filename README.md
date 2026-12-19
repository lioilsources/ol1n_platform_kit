# ol1n_platform_kit

Sdílený Go kód TerraReality a MegaJob.

Obsahuje:
- pracovní prostory s row-level security;
- auditní záznam;
- feature flagy.

Další balíčky přibudou (viz `docs/ADR/0001-k1-platform-cut.md`).

## Použití

```go
import (
	"github.com/lioilsources/ol1n_platform_kit/audit"
	"github.com/lioilsources/ol1n_platform_kit/schema"
	"github.com/lioilsources/ol1n_platform_kit/tenancy"
)

// Nejdřív migrace aplikace (splní smlouvu), pak migrace knihovny.
err := tenancy.Migrate(ctx, pool, lockKey,
	tenancy.MigrationSet{FS: appMigrations, Table: "goose_db_version"},
	schema.Migrations())

t := tenancy.Tenancy{Role: "megajob_app"}
err = t.AsUser(ctx, pool, userID, func(tx pgx.Tx) error {
	// ... změna pod RLS ...
	return audit.Record(ctx, tx, audit.Event{Entity: "shift", Action: "shift.accept"})
})
```

Co musí aplikace poskytnout (smlouva): tabulky `users(id)` a `organizations(id)` a funkce `uuid_v7()`, `app_current_user()` a `app_user_org_ids()`. Ukázka je v `sqlc/contract.sql`.

## SMS přes HTTP bránu

`notify.SMSGateway` je `notify.Sender` pro skutečné SMS. Poskytovatele popisuje rozhraní `notify.SMSProvider`: sestaví HTTP požadavek a vyhodnotí odpověď. Zbytek dělá knihovna:

- číslo musí být v E.164 (`+420777000001`), jinak `ErrSMSNumber`; normalizaci dělá aplikace;
- jeden pokus má timeout (10 s), pokusy jsou nejvýš 3 a opakují se jen dočasné chyby (`ErrSMSTemporary`);
- limit zpráv za minutu (30), nad limit `ErrSMSRateLimited`;
- chyba doručení se vrací volajícímu;
- v logu a v chybě je číslo maskované (`notify.MaskPhone`), text zprávy nikdy.

```go
sms := &notify.SMSGateway{Provider: provider, Log: log}
sender := notify.Router{Email: email, SMS: sms}
```

Adaptér konkrétního poskytovatele v knihovně zatím není.

## Ostrý e-mail přes SMTP

`notify.SMTP` bez dalšího nastavení mluví jako dřív (Mailpit: bez TLS, bez přihlášení). Pro ostrý relay nastav:

```go
email := &notify.SMTP{
	Addr: "smtp.example.com:587", From: "Appka <noreply@example.com>", IDDomain: "example.com",
	Auth:       smtp.PlainAuth("", user, password, "smtp.example.com"),
	RequireTLS: true, // port 465: ImplicitTLS
	Attempts:   2,    // jen když posíláš synchronně; fronta jobů opakuje sama
}
```

- `RequireTLS` odmítne relay bez STARTTLS; bez něj jde spojení při chybějící nabídce nešifrovaně.
- Jeden pokus má timeout (15 s). Opakují se jen dočasné chyby (`ErrMailTemporary`: síť, timeout, odpověď 4xx).
- Chyba se vrací volajícímu s maskovaným příjemcem (`notify.MaskEmail`). `notify.Log` maskuje příjemce také.

## Vývoj

```
make gen gen-check lint test
TEST_DATABASE_URL=postgres://… make test   # včetně integračních testů
```
