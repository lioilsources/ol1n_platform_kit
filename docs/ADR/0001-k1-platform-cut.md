# ADR 0001: Řez K1, platforma

Stav: přijato, 27. 11. 2026. Zdroj: plán MegaJob v5, kap. 20.2 (STOP 13: název `ol1n_platform_kit`).

## Kontext

TerraReality a MegaJob mají stejný stack: Go, pgx, sqlc, goose, PostgreSQL s row-level security. Sdílený kód se nemá kopírovat. Vytáhne se z TerraReality do tohoto modulu a TerraReality ho začne používat, aniž by se rozbila.

Překážky v TerraReality:

- Všechny dotazy jsou v jednom generovaném balíčku `internal/db`. Audit, flagy a notifikace přes něj dostávají `db.Querier`. Jen `audit.Record` má 95 volání.
- Název role (`terra_app`), zámek migrací a FS migrací jsou napevno.
- Tabulky jako `users` a `organizations` mají sloupce specifické pro TerraReality (e-mail povinný, TOTP, role pronájmu). MegaJob potřebuje jiné (přihlášení telefonem, role koordinátor a řemeslník).

## Rozhodnutí

1. **Knihovna nevlastní identitu.** Uživatelé, organizace a členství zůstávají v aplikaci. Knihovna od aplikace vyžaduje **smlouvu**:
   - tabulky `users(id uuid)` a `organizations(id uuid)`;
   - funkce `uuid_v7()`, `app_current_user()` a `app_user_org_ids()`.
   
   Smlouvu popisuje `sqlc/contract.sql` a testy ji vytvářejí v `internal/kittest`.
2. **Tabulky knihovny mají vlastní historii migrací.** Migrace jsou v `schema/migrations` a goose je vede v tabulce `ol1n_kit_schema_version`, takže se nikdy nepotkají s historií aplikace.
   - Migrace jsou idempotentní: `IF NOT EXISTS` a politiky RLS hlídané blokem `DO`. U TerraReality, kde tabulky už vytvořila její vlastní historie, proběhnou naprázdno. Názvy a sloupce tabulek zůstávají stejné jako v TerraReality.
   - Aplikace spouští `tenancy.Migrate(ctx, pool, zámek, svojeSada, schema.Migrations())`: nejdřív své migrace, které splní smlouvu, pak migrace knihovny.
   - Migrace knihovny nic negrantují. Práva na nové tabulky dává aplikace přes `ALTER DEFAULT PRIVILEGES`.
3. **Každý balíček s tabulkou má vlastní sqlc kód** v `<balíček>/internal/<x>q` a pracuje s `DBTX`, který splňuje `pgx.Tx` i pool. Generovaný typ aplikace knihovna nikdy nevidí.
4. **Přechod TerraReality po malých krocích.** Kde aplikace protahuje svůj `db.Querier` desítkami volání, zůstává v ní tenký shim. Příklad: `audit.Build` vrací `audit.Row`, jehož pole jsou shodná s parametry `InsertAuditEvent` v TerraReality, takže shim řádek převede přímo a 95 volání se nemění. Nový kód (MegaJob) volá `audit.Record(ctx, tx, …)`.
5. **Volající a metadata požadavku** nese balíček `principal`. Auth middleware aplikace je do kontextu uloží vedle svých vlastních typů.
6. **RLS:** role a nastavení aktuálního uživatele jsou konfigurace (`tenancy.Tenancy{Role: "terra_app"}`), ne konstanty.

## Pořadí řezu K1

| Krok | Balíčky | Stav |
|---|---|---|
| K1a | `tenancy`, `principal`, `audit`, `flags`, `schema` | hotovo v knihovně |
| K1b | `notify` (outbox, šablony, push, web push; tabulka `push_devices`) | hotovo v knihovně |
| K1c | `storage`, `realtime` (bez tabulek; kanál přes `realtime.Channel(prefix, id)`) | hotovo v knihovně |
| K1d | `ruian` (tabulky `ruian_places`, `ruian_staging`; rozšíření postgis, pg_trgm, unaccent), `typstdoc` (z `leasing.Typst` a `billing.InvoiceRenderer`) | hotovo v knihovně |

Každý krok je samostatný PR do TerraReality. Hotovo znamená, že v TerraReality projde `make test`, `make lint`, `make gen-check` a `make e2e`.

## Důsledky

- Do TerraReality přibude závislost na verzi knihovny se značkou a pro místní vývoj `go.work`.
- Změna tabulky knihovny jde jen migrací knihovny, nikdy migrací aplikace.
- Verze knihovny nesmí povýšit závislosti TerraReality (pgx, goose, x/*). Při změně se srovnávají s jejím `go.mod`.
