# Teldrive Gallery — Panduan Deploy di VPS Docker (2 GB RAM / 2 vCPU)

Fork custom dari `tgdrive/teldrive` v2 ini menambahkan pengalaman galeri foto & video ala **Immich** (tanpa face recognition) di atas Telegram cloud storage:
- **Timeline Galeri (`/photos`)**: Pengelompokan foto/video per tanggal (berdasarkan EXIF `DateTimeOriginal` / tanggal video / tanggal pesan Telegram), *month scrubber* di sisi kanan, filter Foto / Video / Favorit, dan bulk drag-and-drop upload.
- **Fullscreen Lightbox**: Navigasi keyboard (`←`/`→`/`Esc`/`i`/`f`), zoom foto, pemutar video streaming byte-range (`@vplayer/react`), dan panel detail EXIF.
- **Albums (`/albums`)**: Buat & kelola album tanpa menduplikasi file di Telegram.
- **Telegram Group / Channel Legacy Importer (`/import`)**: Tarik foto & video lama yang sudah terlanjur dikirim ke Grup (Basic Group / Supergroup), Channel, atau Saved Messages tanpa duplikasi. Video & file disalin *server-side* di Telegram (0 bandwidth VPS), sedangkan foto terkompresi disimpan sebagai JPEG ke Storage Channel Teldrive.
- **Hemat RAM untuk VPS 2 GB**: FFmpeg thumbnail worker berjalan *concurrency = 1* dengan loopback HTTP Range proxy (cukup baca 1–4 MB dari video besar tanpa download full file ke disk), `GOMEMLIMIT=1100MiB`, dan PostgreSQL dituning ke ~384 MB.

---

## 1. Persiapan di VPS Linux (2 GB RAM / 2 vCPU)

### Tambahkan Swap 2 GB (sangat disarankan untuk build Docker pertama kali)
```bash
sudo fallocate -l 2G /swapfile
sudo chmod 600 /swapfile
sudo mkswap /swapfile
sudo swapon /swapfile
echo '/swapfile none swap sw 0 0' | sudo tee -a /etc/fstab
```

### Buat file konfigurasi `config.toml` dan `.env`
```bash
cp config.gallery.sample.toml config.toml
```
Generate dua key acak dan password PostgreSQL:
```bash
openssl rand -hex 32      # masukkan ke security.signing-key
openssl rand -base64 32   # masukkan ke security.data-key (WAJIB base64 32 byte)
openssl rand -hex 16      # masukkan ke .env sebagai POSTGRES_PASSWORD
```
Edit `config.toml`:
- Isi `security.signing-key` dan `security.data-key`.
- Isi `security.allowed-users = ["username_telegram_kamu"]` agar **hanya akun Telegram kamu** yang bisa login!

Buat file `.env`:
```env
POSTGRES_PASSWORD=isi_password_random_tadi
# Ubah ke 0.0.0.0:8080 jika akses langsung via IP, atau biarkan 127.0.0.1:8080 jika pakai Caddy/Nginx/Cloudflare Tunnel
TELDRIVE_BIND=127.0.0.1:8080
```

---

## 2. Jalankan dengan Docker Compose

```bash
docker compose -f docker-compose.gallery.yml up -d --build
```

Cek log & status:
```bash
docker compose -f docker-compose.gallery.yml ps
docker compose -f docker-compose.gallery.yml logs -f teldrive-gallery
```

---

## 3. Langkah Pertama Setelah Online

1. Buka web di browser (`http://<ip-atau-domain>:8080`), lalu **login dengan akun Telegram kamu** (QR Code / Nomor HP).
2. **(Opsional tapi disarankan untuk speed)** Buat 2–4 bot di `@BotFather`, lalu masukkan tokennya di **Settings → Bots** (Teldrive otomatis meng-invite bot ke Storage Channel).
3. Masuk ke menu **Import TG (`/import`)**, pilih **Grup Telegram lamamu**, beri nama Album (mis. `Jalan-Jalan`), lalu klik **Start Import / Sync**.
4. Semua foto & video lamamu akan langsung tampil rapi di **Photos (`/photos`)** dan **Albums (`/albums`)**!

---

## 4. Backup Database PostgreSQL Berkala (Penting!)

File foto & video aman di Telegram, tetapi indeks album/folder/part ada di PostgreSQL. Jalankan cron backup ringan harian:
```bash
docker compose -f docker-compose.gallery.yml exec -T postgres pg_dump -U teldrive teldrive | gzip > backup_teldrive_$(date +%F).sql.gz
```
