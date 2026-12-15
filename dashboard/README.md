# Dashboard (Phase 1)

Struktur terpisah:

- `dashboard/backend` -> API dashboard live (Go + SQL Server)
- `dashboard/frontend` -> UI dashboard (HTML + CSS + vanilla JavaScript)

## Stack yang dipakai

- Backend: **Go net/http** + driver `go-mssqldb`
- Frontend: **Vanilla HTML/CSS/JS** (tanpa framework dulu, supaya cepat live)
- Database: tabel existing `dbo.Zigbee_OutputLog`, `dbo.Zigbee_DeviceState`

## Jalankan backend

Pastikan `.env` root sudah ada dan berisi:

- `SQL_HOST`
- `SQL_PORT`
- `SQL_DATABASE`
- `SQL_USERNAME`
- `SQL_PASSWORD`
- opsional `DASHBOARD_HTTP_ADDR` (default `:8090`)

Run:

```powershell
go run .\dashboard\backend
```

Cek:

- `http://127.0.0.1:8090/healthz`
- `http://127.0.0.1:8090/api/dashboard/summary`

## Jalankan frontend

Cara paling cepat (VS Code Live Server / python simple server). Contoh:

```powershell
cd .\dashboard\frontend
python -m http.server 8089
```

Buka:

- `http://127.0.0.1:8089`

Frontend default call API ke `http://127.0.0.1:8090`.
Kalau backend beda host, set di browser console:

```js
localStorage.setItem("gistex_api_base", "http://10.5.0.107:8090")
```

