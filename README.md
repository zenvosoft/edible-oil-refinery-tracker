# Edible Oil Refinery Tracker

Follows crude edible oil from the weighbridge through tanks and refining stages into packs. It shows what was lost, what the loss should have been, and which tankers are in a packed lot.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms and API with test data, and by unit tests for tank mixing, settlement, batch balance and packing.
It has not been used in production and was not connected to a real weighbridge, flow meter, scale or control system. See [Limits](#limits).

## Features

- **Crude intake**: document, previous cargo, seals, full and empty weight, FFA, moisture and impurities, phosphorus. A tanker with a previous cargo that is not on your list cannot be accepted. Other findings need a production manager and a reason.
- **Settlement**: shortage against the invoice, claim above the weighing tolerance, and price deduction for FFA.
- **Tanks** with content, average FFA and average cost of the mixture, all movements, stock counts in kilograms or in litres with temperature, and bulk shipments.
- **Refining batches** on a route of stages. Each stage has an expected loss that depends on the FFA removed and the bleaching earth used.
- **Material balance of each batch** with fat in by-products and the part that nobody can account for. Above the limit it needs a cause.
- **Laboratory and release** by two persons. A batch that fails repeats a stage or goes back to crude.
- **Packing lots** with net weight checks, giveaway, loss, cases and best before date.
- **Traceability in both directions**: tanker, batch, lot, through mixed tanks and recycled batches.
- **Reports**: losses by stage and oil, stock movement of every tank, record of each supplier. CSV export.
- **CSV import** of weighbridge tickets and a JSON API.

## Set up

1. Under Plant rules enter the currency, the limits and the accepted previous cargoes. The list is empty at first, so no tanker can be accepted before you fill it.
2. Add the oils with their density and limits, then tanks, suppliers and packs.
3. Add a refining route and its stages with the expected losses.
4. Register the first tanker. To enter oil that is already in a tank, register it as a delivery from your own site.

## Rules and formulas

- Net = full − empty. Short = invoiced − net. A shortage above the tolerance is a claim.
- Weight to pay = net weight for a claim, otherwise the invoiced weight. Quality deduction in % = (FFA − basis) × deduction, never below zero.
- Tank average after an inflow = (kg × average + kg in × value in) ÷ (kg + kg in), for FFA, moisture and cost.
- Expected loss of a stage = in × fixed loss + in × (FFA in − FFA out) × factor + bleaching earth × oil it holds.
- Not accounted for = charge − output − fat in by-products − moisture and impurities of the crude.
- Refining factor = loss in % ÷ FFA of the crude in %.
- Kilograms of a stock count = litres × (density at 20 °C − change for each °C × (temperature − 20)).
- Nominal weight of a pack = litres × density at 20 °C. Giveaway = good packs × (mean net weight − nominal). Packing loss = oil used − oil in good packs.
- Oil in a tank mixes. Everything that came in since the tank was last empty (less than 0.5 kg) counts as a possible source of what goes out.
- Deliveries, batches and lots keep the limits and expected losses that were valid when they started.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later and nothing else.

    go run .

Open http://127.0.0.1:8079 and enter the setup code printed in the terminal.

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8079` | listen address |
| `DATA_DIR` | `data` | data folder; one running copy per folder |
| `TLS_CERT`, `TLS_KEY` | – | serve HTTPS |
| `COOKIE_SECURE` | – | set to `true` behind an HTTPS proxy |

## Weight file

    delivery,weighing,kg
    D-0001,full,40280
    D-0002,empty,15110

`weighing` is `full` before the delivery is accepted and `empty` after it. Semicolons with decimal commas are accepted. One wrong line stops the whole file.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Plant today | `/dashboard` | Viewer |
| Crude intake | `/deliveries` | Viewer |
| Tanks | `/tanks` | Viewer |
| Refining batches | `/batches` | Viewer |
| Packing | `/runs` | Viewer |
| Losses | `/losses` | Viewer |
| Material balance | `/balance` | Viewer |
| Import weights | `/import` | Plant operator |
| Oils | `/oils` | Viewer |
| Suppliers | `/suppliers` | Viewer |
| Refining routes | `/routes` | Viewer |
| Packs | `/packs` | Viewer |
| Plant rules | `/settings` | Production manager |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
|---|---|
| Viewer | see everything, export, print |
| Plant operator | register, weigh, test and accept good tankers, run batches, enter laboratory results, pack, count, ship |
| Production manager | also master data, plant rules, tankers with findings, corrected weights, release, repeat, pump back, posting of stock counts |
| Administrator | also users, API tokens, audit trail, backup |

The person who entered the laboratory result of a batch cannot release it.

## API

Create a token under API tokens.

    TOKEN=...
    BASE=http://127.0.0.1:8079/api/v1

    curl $BASE/tanks -H "Authorization: Bearer $TOKEN"
    curl -X POST $BASE/deliveries/D-0001/weighings -H "Authorization: Bearer $TOKEN" -d '{"weighing":"full","kg":40280}'
    curl -X POST $BASE/batches/B-17/stages -H "Authorization: Bearer $TOKEN" \
      -d '{"out_kg":28700,"ffa_percent":0.1,"by_product_kg":3000,"by_product_fat_percent":40,"by_product_tank":"B1"}'
    curl -X POST $BASE/lots/L1/checks -H "Authorization: Bearer $TOKEN" -d '{"net_g":926}'
    curl $BASE/lots/L1 -H "Authorization: Bearer $TOKEN"

`stages` finishes the next open stage of the batch. `earth_kg` is accepted for a stage with bleaching earth. A lot answers with its
batches and deliveries. Refused requests return 422 with `{"error":"..."}`.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| GET | `/api/v1/tanks` | Viewer |
| GET | `/api/v1/deliveries/{number}` | Viewer |
| POST | `/api/v1/deliveries/{number}/weighings` | Plant operator |
| GET | `/api/v1/batches/{number}` | Viewer |
| POST | `/api/v1/batches/{number}/stages` | Plant operator |
| GET | `/api/v1/lots/{lot}` | Viewer |
| POST | `/api/v1/lots/{lot}/checks` | Plant operator |
<!-- /endpoints -->

## Limits

- There is no driver for weighbridges, flow meters, checkweighers or control systems. Weights are typed in, imported or sent through the API.
- Movements are booked at the time they are entered. They cannot be dated back.
- The expected losses are your figures. The application does not know the guarantee values of your plant.
- Water, steam, caustic, acid and energy are not recorded. Fatty acids and soap in by-products count as fat, as measured by your laboratory.
- Tracing names every possible source. It cannot tell how much of a tanker is in one bottle.
- Finished goods are counted when a lot ends. There is no warehouse for them and no customer orders.
- The list of accepted previous cargoes, the limits for oil and the allowed shortage of a pack come from contracts and law. Check them with your authority, your contract and, for sea and tank transport, the lists that FOSFA International publishes.
- Net weight checks are for production. They do not replace the legal control of fill quantities.
- One server with one data folder. There is no synchronisation between sites.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->
