# ol1n_platform_kit

## Účel
Go modul sdílený TerraReality a MegaJob: tenancy a row-level security, audit, feature flagy, později notifikace, úložiště, realtime, RÚIAN a Typst. Rozhodnutí: `docs/ADR/0001-k1-platform-cut.md`.

## Build a test
```
make gen        # sqlc
make gen-check
make lint       # go vet + staticcheck
make test       # integrační testy jen s TEST_DATABASE_URL (CI má postgres:17)
```

## Mapa
- `tenancy/`: pool, transakce, `AsUser`/`Elevate` (RLS), migrace s vlastní tabulkou verzí.
- `principal/`: volající a metadata požadavku v kontextu.
- `storage/`, `realtime/`, `typstdoc/`: S3, Centrifugo, PDF z Typstu (bez tabulek).
- `audit/`, `flags/`, `notify/`, `ruian/`: balíčky s tabulkou; sqlc kód v `internal/<x>q`, dotazy v `queries.sql`.
- `schema/migrations/`: goose migrace knihovny (tabulka `ol1n_kit_schema_version`).
- `sqlc/contract.sql`: smlouva, kterou plní aplikace.
- `internal/kittest/`: izolované schéma pro integrační testy.

## Invarianty
- Hodnoty, které aplikace už nasadila, jsou parametry, ne konstanty (sůl VAPID, domény mock adres): jejich změna by rozbila odběry a e-maily.
- Knihovna nezná nájem ani zakázku; doménové typy zůstávají v aplikacích.
- Migrace knihovny jsou idempotentní a odpovídají tabulkám v TerraReality: její data se nestěhují.
- Generovaný kód (`*/internal/*q/`) needituj ručně.
- Verze závislostí nesmí přeskočit `services/api/go.mod` v TerraReality.
- Změna veřejného API = nová značka verze; obě aplikace si verzi připínají.
- SMS (`notify.SMSGateway`): číslo jde do logu a do chyby jen maskované, text zprávy nikdy. Adaptér (`SMSProvider`) v chybě necituje URL ani odpověď brány.
- E-mail: `notify.SMTP` s nulovým nastavením musí dál fungovat proti Mailpitu (bez TLS); `notify.Log` a chyby nesou příjemce jen maskovaného (`MaskEmail`).
