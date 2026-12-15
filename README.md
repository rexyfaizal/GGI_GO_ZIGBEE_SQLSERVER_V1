# GGI SMART SEWING RFID OUTPUT — Go Backend V1 (staging)

**Jaringan yang SUDAH ADA:** Seeed XIAO ESP32-C6 Zigbee → Zigbee2MQTT → MQTT Broker → Go → SQL Server `10.5.0.107:1433`.

Go **menggantikan Node-RED untuk alur baru ini saja**. Tidak mengubah firmware, converter `simon.mjs`, atau flow SIMON. Zigbee2MQTT tetap diperlukan sebagai penghubung Zigbee ke MQTT. Program tidak memerlukan Wi-Fi pada ESP32.

## Penting sebelum memulai

- Firmware Zigbee GGI **V1 masih LOGIN LOKAL** dan sebelumnya `ALLOW_ANY_RFID_FOR_TEST=true`. SQL hanya mencocokkan/mencatat identitas, **BELUM mengizinkan atau menolak login di ESP32**. Ini STAGING, bukan verifikasi identitas terpusat untuk produksi.
- `output_total` yang dilaporkan firmware adalah **kumulatif lifetime alat**, bukan output per jam dan bukan event per penekanan. Stored procedure menghitung `delta = total_baru - total_lama`, dan menghindari duplikasi snapshot.
- Satu pesan Zigbee terdiri atas beberapa endpoint, sehingga service Go menunggu paket stabil selama 550 ms agar data RFID+login+output digabung.
- `ZB OK` hanya berarti terhubung ke Zigbee, **bukan** bahwa output sudah disimpan oleh SQL Server. Tidak ada ACK SQL → TFT pada firmware ini.
- Untuk perpindahan operator, laporan terlambat, atau kartu tidak dikenal, jumlah tetap tersimpan dengan `UNASSIGNED` (perlu audit); tidak otomatis masuk total `ACCEPTED`.
- Jalur reporting Zigbee atau MQTT bisa kehilangan snapshot. Total kumulatif dapat mengurangi risiko hilangnya hitungan, tetapi **tidak menjamin identitas/tanggal tiap penekanan**. Untuk produksi final sebaiknya tambahkan event ID per tombol + ACK server + buffer di ESP32.

## 1. Periksa SQL Server `10.5.0.107:1433`

Pada Windows tempat Go akan dijalankan, jalankan PowerShell:

```powershell
Test-NetConnection 10.5.0.107 -Port 1433
```

Target `TcpTestSucceeded : True`. Kalau False, periksa TCP/IP SQL Server, port instance, Windows firewall, dan routing. Jangan membuka port 1433 ke internet publik.

Buka SSMS, login pada server `10.5.0.107,1433` dengan akses membuat database (atau minta DBA menyiapkan terlebih dahulu).

1. Jalankan **`sql/01_create_database.sql`** dalam SSMS.
2. Database uji `GGI_Sewing_Zigbee_Test` dibuat jika belum ada.
3. Coba tes transaksi yang otomatis di-rollback dengan `sql/04_smoke_test_rollback.sql` (opsional).
4. Lengkapi kartu operator asli lewat `sql/02_operator_template.sql`. Ganti data contoh dengan RFID dan identitas nyata Anda.
5. Untuk service, berikan SQL Login dengan hak **CONNECT** database + **EXECUTE** pada `dbo.usp_GGIZ_SaveSnapshotV2` + **SELECT** pada `dbo.vw_GGIZ_DailyOutput`. Tidak diperlukan hak sysadmin untuk service.

**Jangan** gunakan database/tabel SIMON produksi untuk percobaan pertama. Schema saat ini: `GGIZ_Operator`, `GGIZ_DeviceState`, `GGIZ_OutputLog`, `GGIZ_DeviceEvent`.

## 2. Konfigurasi MQTT

Buka **Zigbee2MQTT → Settings → MQTT** dan baca **alamat host/port MQTT broker yang sebenarnya**. **`10.5.0.107:8092` adalah port web Zigbee2MQTT, bukan MQTT**.

Dalam paket, nilai `MQTT_BROKER=tcp://10.5.2.222:1883` adalah **contoh broker yang digunakan source SIMON terdahulu; HARUS dicocokkan**. Jika Zigbee2MQTT memakai broker lain, ubah sesuai konfigurasi.

Verifikasi friendly name perangkat Zigbee2MQTT adalah `GGI_SW_OUT_TEST_01` atau masih `0x10bda3fffe9ebbc4` (IEEE yang tercatat). Service Go subscribe `zigbee2mqtt/#`, **tetapi hanya memproses dua alias tersebut**, sehingga perangkat SIMON lain diabaikan. Topic dengan base `zigbee2mqtt/simon/` juga didukung selama bagian terakhir adalah alias yang diizinkan.

Data converter `ggi_sewing_output.mjs`:

```json
{"output_total":2,"login":1,"rfid_hi":13,"rfid_lo":51887,"linkquality":102}
```

Digabung menjadi RFID **`0001351887`**. Itu hanya contoh; input sebenarnya mengikuti kartu yang digunakan. Tidak ada payload `+1`; SQL menghitung delta pada total.

## 3. Jalankan via Docker (disarankan)

Salin paket ke host Linux/Docker (bisa `10.5.0.107` bila host ini menjalankan Docker). Pastikan host bisa menjangkau port SQL 1433 dan broker MQTT.

```bash
cd GGI_GO_ZIGBEE_SQLSERVER_V1
cp .env.example .env
nano .env
```

Isi paling sedikit:

```env
SQL_HOST=10.5.0.107
SQL_PORT=1433
SQL_DATABASE=GGI_Sewing_Zigbee_Test
SQL_USERNAME=akun_sql_khusus_ggi
SQL_PASSWORD=isi_sendiri_jangan_dibagikan
MQTT_BROKER=tcp://alamat-broker-sebenarnya:1883
DEVICE_IEEE=0x10bda3fffe9ebbc4
DEVICE_ALIASES=GGI_SW_OUT_TEST_01,0x10bda3fffe9ebbc4
```

**Jangan mengirim username/password database ke chat.** Simpan `.env` hanya pada server, atur izin akses, dan jangan commit ke Git. Jika SQL Server mewajibkan TLS, sesuaikan `SQL_ENCRYPT` serta sertifikatnya. `SQL_ENCRYPT=disable` dalam contoh hanya untuk LAN testing dan mengirim login SQL tanpa perlindungan transportasi yang memadai.

Jalankan:

```bash
docker compose up -d --build
docker compose logs -f --tail=100 ggi-sewing-go
```

Service ini menambahkan container baru `ggi-sewing-go`. **Tidak** menghentikan Zigbee2MQTT dan **tidak** mengganti port 8092.

HTTP health check hanya diekspos ke localhost host Docker pada port 8087:

```bash
curl http://127.0.0.1:8087/healthz
curl 'http://127.0.0.1:8087/api/v1/summary?date=2026-12-03'
```

Jika service dijalankan **langsung di Windows**, buka PowerShell dari folder proyek, instal Go, lalu:

```powershell
Copy-Item .env.example .env
notepad .env
.\run_windows.ps1
```

Script PowerShell memuat `.env`, kemudian menjalankan `go run ./cmd/ggi-sewing`. Pertama kali memerlukan internet untuk mengunduh modul Go dan dapat dikompilasi dari source. Atur Windows Firewall; HTTP di Windows akan bind ke semua interface bila `HTTP_ADDR=:8087` tidak diubah (ganti ke `127.0.0.1:8087` jika hanya lokal).

## 4. Cara uji

1. Pastikan `docker compose logs` menampilkan `MQTT subscribed` dan `SQL Server connected` (atau layanan pulih setelah SQL siap).
2. **Baseline:** snapshot pertama dari perangkat menjadi `BASELINE` dan **tidak** mencatat output historis.
3. Tap kartu RFID. `login=1` dan nomor RFID muncul dalam state Zigbee2MQTT.
4. Tekan POWER SW satu kali. `output_total` bertambah pada Zigbee2MQTT; periksa log Go `result=INSERTED` atau `result=UNASSIGNED`.
5. Jalankan `sql/03_monitoring.sql` dari SSMS.
6. Kirim ulang snapshot total yang sama: SQL tetap mencatat delta nol, tanpa record output ganda.
7. Logout dengan tap kartu sama, lihat event `LOGOUT` di `GGIZ_DeviceEvent`.

Jika total sebelumnya telah 125 sebelum Go dijalankan, **125 menjadi baseline**. Tekanan tombol baru 126 menghasilkan delta 1. Tidak membuat output historis palsu.

## 5. Hal yang perlu dipastikan jika tidak ada data

- SQL login belum diisi atau tidak bisa terhubung ke `10.5.0.107:1433`.
- MQTT broker salah; **port 8092 bukan 1883**.
- `DEVICE_ALIASES` tidak sama dengan friendly name Zigbee2MQTT.
- Zigbee2MQTT menampilkan update state, tetapi MQTT payload belum masuk ke broker yang digunakan Go.
- `GGIZ_Operator` belum berisi nomor kartu valid → data output ditandai `UNASSIGNED` dan tidak masuk summary ACCEPTED.
- Driver SQL `encrypt=disable` mungkin ditolak oleh kebijakan SQL Server; aktifkan TLS dengan sertifikat terpercaya untuk produksi.
- Go belum mendapat empat field `output_total`, `login`, `rfid_hi`, `rfid_lo` (periksa payload live; converter dapat mengirim per endpoint).

## 6. Endpoints dan query monitoring

- `GET /healthz` → koneksi MQTT, SQL, status terakhir.
- `GET /api/v1/summary?date=YYYY-MM-DD` → total output ACCEPTED tanggal WIB per operator/proses; **belum dilindungi login dan tidak boleh dipublikasikan langsung ke internet**.
- SSMS: `sql/03_monitoring.sql` untuk melihat semua record output dan status UNASSIGNED.

## 7. Batasan dan prioritas untuk produksi final

Firmware saat ini belum melakukan server-side auth, ACK setiap event, dan transaksi per tekan. Saat mengganti operator di tengah snapshot yang tertunda, output bisa diberi status `UNASSIGNED` agar tidak keliru dikreditkan. Langkah selanjutnya untuk produksi adalah menambah Zigbee custom auth dua arah seperti SIMON, event ID per tekanan, ACK server, dan buffer pending di ESP32.

**Status pengujian paket ini:** parser Go dan unit test berjalan; koneksi ke SQL Server/IP jaringan Anda serta build paket penuh belum diuji langsung dari lingkungan ini. Pada komputer/server yang punya internet untuk dependensi Go, jalankan `go mod tidy` dan `go test ./...` sebelum deploy.
