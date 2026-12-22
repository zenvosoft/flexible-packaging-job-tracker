# Flexible Packaging Job Tracker

Follows reels of film through printing, lamination and slitting until they leave the plant. It knows which supplier
lots are in every finished reel, and where the metres and kilograms went.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run through its
pages, forms and API with test data. It has not been used in production: try it with a few jobs first.

## Features

- **Jobs** hold customer, ordered kilograms, due date, the films from outside to inside, ink, adhesive, web width and
  lanes. Printing, one or two laminations and slitting follow from this structure.
- **Metres for each step** are worked out from the ordered weight with your waste allowances, and the film still needed is
  compared with the stock.
- **Machine page** for the operator: scan the reel on each unwind, book finished reels or cuts, record waste, finish.
- **Wrong reels are refused:** wrong film, another job, too narrow, on hold, or still curing.
- **Curing time** of the adhesive is checked before slitting. A planner can change it for a job.
- **Metre balance:** what was unwound must be good web, waste or a rest on the reel. A gap above your tolerance needs a
  written reason before the run can finish.
- **Trace in both directions:** from a supplier lot to every delivery, and from a finished reel back to the films.
- **Recall:** put a film reel on hold together with everything made of it. The answer names reels that already left.
- **Finished reels** are booked out with a delivery note and a packing list, with a check of the accepted over-delivery.
- **Reports** show waste by reason and machine, trim, unexplained length, speed, and the yield of each job.
- Reel labels with Code 39 bars, a scan field, CSV export, and a JSON API for machine counters.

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

Needs Go 1.24 or later. There are no other dependencies.

    go run .

Open http://127.0.0.1:8112. On the first start, the console prints a setup code for creating the administrator.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8112` | Address to listen on. Use `0.0.0.0:8112` to reach it from other computers |
| `DATA_DIR` | `data` | Folder for the database. Back it up, or use "Download backup" |
| `TLS_CERT`, `TLS_KEY` | empty | Certificate files for HTTPS |
| `COOKIE_SECURE` | empty | Set to `true` behind an HTTPS proxy |

## Set up

1. Films, with thickness and density from the data sheet of the supplier.
2. Machines: presses, laminators and slitters.
3. Waste allowances for each process. They start at zero.
4. Receive the film that is in the plant, and label the reels.
5. Users: one for each operator, so that every count carries a name.

## How the numbers are worked out

- Film weight in g/m² = thickness in µm × density in g/cm³. Laminate = films + dry ink + dry adhesive for each lamination.
- Weight in kg = metres × width in mm × g/m² ÷ 1,000,000. All weights follow from metres, no scale is read.
- Example: PET 12 µm (16.8) + ink 1.2 + adhesive 1.8 + PE 50 µm (46.0) = 65.8 g/m². An order of 1000 kg on 4 lanes of
  250 mm needs 15,198 m of finished web.
- Input of a step = good metres it must make ÷ (1 − running waste) + set-up, rounded up. The step before must make
  this length.
- Unexplained length = used from unwind 1 − good − waste. The tolerance is a share of the used length.
- Trim = metres × (reel width − lanes × finished width), as weight.
- Yield = finished kg ÷ (finished + waste + trim + scrapped + unexplained kg). Reels between the steps are not counted.
- A made reel gets as parents all reels that were on the machine since the reel before it. At a splice this can name one
  reel too many, but it never leaves one out.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Scan or find | `/find` | Viewer |
| Jobs | `/jobs` | Viewer |
| Runs | `/runs` | Viewer |
| Reels | `/reels` | Viewer |
| Receive film | `/receive` | Machine operator |
| Deliveries | `/deliveries` | Viewer |
| Waste and yield | `/reports` | Viewer |
| Films | `/films` | Viewer |
| Machines | `/machines` | Viewer |
| Waste allowances | `/norms` | Viewer |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
| --- | --- |
| Viewer | Read everything |
| Machine operator | Also receive film, run machines, move reels, put them on hold, and book deliveries |
| Production planner | Also manage jobs, films, machines and allowances, release and scrap reels, and deliver more than accepted |
| Administrator | Also manage users, API tokens, the audit trail and backups |

## API

An administrator creates tokens under "API tokens". Use a machine operator token for a machine counter.

    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8112/api/v1/runs
    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8112/api/v1/reels/S00012

    curl -X POST http://127.0.0.1:8112/api/v1/runs/3/output -H "Authorization: Bearer TOKEN" \
      -d '{"metres":6000,"splices":1,"ref":"slitter1-000412"}'
    curl -X POST http://127.0.0.1:8112/api/v1/runs/3/waste -H "Authorization: Bearer TOKEN" \
      -d '{"metres":35,"reason":"Set-up","ref":"slitter1-000413"}'

The list of runs gives the `id` of what runs on each machine now. Send a unique `ref` with every count. If the same `ref`
comes again while the run is open, the answer has status 200 and nothing is counted twice. The reasons are those on the
machine page. The answer about a reel holds `made_of`, `went_into` and `deliveries`. A refused request answers 422 with
an `error` text.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| GET | `/api/v1/jobs` | Viewer |
| GET | `/api/v1/jobs/{number}` | Viewer |
| GET | `/api/v1/reels/{number}` | Viewer |
| GET | `/api/v1/runs` | Viewer |
| POST | `/api/v1/runs/{id}/output` | Machine operator |
| POST | `/api/v1/runs/{id}/waste` | Machine operator |
<!-- /endpoints -->

## Limits

- Structures of one to three films, with lamination by adhesive. Extrusion coating, pouch making and cold seal are not
  included.
- Weights are worked out from metres. Weigh the reels when you invoice by weight.
- Ink, adhesive and solvent stock is not kept. Residual solvent, bond strength and food contact documents are not checked.
- Film is not reserved for a job, so two jobs can count on the same reel.
- No direct link to machines or scales. Counters can use the API; it was tested with test data, not with a real machine.
- A unit test checks the structure of the bar codes. They were not tried with a real scanner or label printer.
- The database is held in memory, so it suits one plant rather than a whole group.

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
