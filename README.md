# device-management-dev-env

Lokal geliştirme ortamı. Bütün servisler Docker'da, tek bir adresin (`http://localhost`) arkasında
koşar. Üzerinde çalıştığın servisi IDE'den başlatırsın: istekler kendiliğinden ona gider ve
Docker'daki kopyası durur. Kapatınca Docker'daki kopyası kendiliğinden geri gelir. Ne proxy ayarına
ne UI'ın adresine dokunulur; bir servisi yerele almak için komut çalıştırmak gerekmez.

```bash
./dev up             # her şey Docker'da, main'in son commit'inden
./dev env train      # IDE'ye verilecek env'ler; sonra train'i IDE'den başlat, gerisi kendiliğinden
./dev update         # Docker'daki train/device'ı branch'in son commit'ine güncelle
```

## Gereksinimler

- Docker: macOS ve Windows'ta Docker Desktop, Linux'ta Docker Engine. Compose 2.20 ya da üstü
  (`docker compose version`).
- bash: macOS'un kendi bash'i yeter; Windows'ta Git Bash ya da WSL.
- `device-management` reposu bu reponun yanında (`../device-management`). Başka yerdeyse `.env`'de
  `DEVICE_MANAGEMENT_DIR`. İmajlar bu checkout üzerinden, onun `origin`'inden ve senin git
  kimliğinle çekilir.
- Dev ortamına erişim (Keycloak ve MinIO oradan kullanılır, aşağıda).

## İlk kurulum

```bash
git clone https://github.com/chtcngz/device-management.git
git clone https://github.com/chtcngz/device-management-dev-env.git
cd device-management-dev-env
./dev up
```

İlk `./dev up`:
- `.env`'i `.env.example`'dan oluşturur. İçindeki `SAMPLE` değerleri gerçekleriyle değiştir.
- train-service ve device-service imajlarını `main`'in son commit'inden derler (aşağıda). Bu ilk
  seferde birkaç dakika sürer.

Açıldıktan sonra her şey `http://localhost`'tan erişilir. Gateway önekleri siler; servisler kendi
path'lerini görür:

| Adres | Servis | Örnek |
|---|---|---|
| `/train/...` | train-service | `/train/api/devices` → `/api/devices` |
| `/device/...` | device-service | `/device/events/search` → `/events/search` |
| `/user/...` | user-service (örnek) | |
| `/report/...` | report-service (örnek) | |
| `/` | UI (örnek) | |

UI API'yi bu öneklerle, göreli path'le (`/train/...`) çağırmalı.

## Docker'daki servisler hangi koddan: branch

train-service ve device-service'in imajları `device-management`'ın bir branch'inden (ya da tag,
commit) derlenir. `.env`:

```bash
DEVICE_MANAGEMENT_REF=main        # ikisi de buradan
TRAIN_SERVICE_REF=                # yalnız train başka bir branch'ten (boş: yukarıdaki)
DEVICE_SERVICE_REF=
```

- `./dev update` branch'in **son commit'ini** çeker, imajları yeniden derler ve container'ları
  yeniler. Kod değişmediyse derleme önbellekten gelir.
- Bir seferlik başka bir branch: `./dev update train --ref feature/x`. `.env`'e dokunmaz; bir
  sonraki `./dev update` yine `.env`'dekine döner.
- `.` ref'i checkout'un **çalışma kopyasını** olduğu gibi derler (commit'lenmemiş değişiklikler
  dahil): `TRAIN_SERVICE_REF=.`
- `./dev up` var olan imajları kullanır, yalnız olmayanı derler. Güncellemek `./dev update`'in işi.
- Hangi imajın hangi commit'ten derlendiği: `./dev status`.

Çekme işi `device-management` checkout'unda `git fetch` ile yapılır; commit `.dev/src/<servis>`
altına temiz olarak çıkarılır. Checkout'taki branch'in ve dosyaların değişmez.

## Bir servisi lokalde geliştirmek

Örnek olarak train-service:

1. `./dev env train`: makinende çalıştırmak için gereken env'ler ekrana ve
   `.dev/train-service.env` dosyasına yazılır.
2. IDE'de train-service'in run configuration'ına bu dosyayı ver. IntelliJ'de: Run/Debug
   Configurations → Environment variables → dosyadan yükle (ya da EnvFile eklentisi). Port: 8082.
3. Run ya da Debug. Port açıldığı anda:
   - Gateway UI'dan ve diğer servislerden gelen istekleri senin process'ine gönderir; breakpoint'ler
     çalışır.
   - Docker'daki train-service ~2 sn içinde durur.
4. İşin bitince IDE'de durdur. Port 20 sn kapalı kalınca Docker'daki train-service yeniden başlar;
   açılışıyla birlikte ~30 sn sonra istekler ona gider. Arada gateway 502 döner.

train-service ve device-service'i aynı anda IDE'den çalıştırabilirsin; her biri ayrı ayrı
yönlendirilir. Hangi servisin nerede koştuğu: `./dev status`.

**Breakpoint'te beklerken** process portunu açık tutar: istekler ona gider ve bekler; Docker'daki
kopya başlamaz.

**Açılışı debug ediyorsan** (port henüz açılmadan durduğun yer), Docker'daki kopya o arada koşmaya
devam eder. Öncesinde `./dev local train` de: container durur ve sen `./dev docker train` diyene kadar
kapalı kalır.

### Nasıl çalışıyor

İki parça:

- **Gateway (Caddy)** her servisi önce senin makinende (`host.docker.internal:<port>`), orada yoksa
  Docker'da arar. Makinedeki port bağlantıyı reddedince aynı istek container'a denenir. İkisi birden
  açıksa öncelik makinendekindedir.
- **Switch** (`switch.sh`, `switch` container'ı) her 2 sn'de servislerin makinendeki portlarına
  bakar. Port açıksa servisin container'ını durdurur; port `SWITCH_GRACE` (20 sn) boyunca kapalı
  kalınca container'ı yeniden başlatır. Bekleme, IDE'de yeniden başlatmanın arasında container'ın
  açılıp kapanmasını önler. Ne yaptığını ve nedenini loglar: `./dev logs switch`.

Docker'daki kopyanın durması gerekiyor, çünkü gateway yalnız HTTP isteklerini yönlendirir. İkisi
birden açık kalırsa servisin Kafka'daki işini paylaşırlar: cihaz sahipliği, consumer group'lar ve
outbox relay'leri. Debug ettiğin olay Docker'dakine düşebilir.

Switch, container'ları durdurup başlatabilmek için Docker socket'ini kullanır. Yalnız bu yığının
(`dm-dev` projesi) container'larına dokunur.

## UI'ı lokalde geliştirmek

UI'ın dev server'ını `UI_LOCAL_PORT` (varsayılan 5173) portunda başlat ve `http://localhost`'u aç.
Gateway `/`'u önce dev server'a, o yoksa UI container'ına gönderir. API çağrıları aynı adresten
(`/train/...`, `/device/...`) gittiği için CORS ya da proxy ayarı gerekmez. Hot reload çalışır.

- **Linux'ta** dev server'ın yalnız `localhost`'ta değil, bütün arayüzlerde dinlemesi gerekir
  (Vite'ta `--host`); yoksa gateway container'dan ona ulaşamaz.
- **Hot reload bağlanmıyorsa** (Vite): `server.hmr.clientPort: 80` (ya da `GATEWAY_PORT`).
- UI switch'te yok: container'ı kendi başına iş yapmaz; dev server açıkken gateway zaten onu tercih
  eder.
- UI container'ının hangi imajla koşacağı `.env`'de: `UI_TAG` (CI'ın branch başına ürettiği tag
  neyse).

## Komutlar

| Komut | Ne yapar |
|---|---|
| `./dev up` | Yığını başlatır; imajı olmayan servisi derler. Makinende koşan servisi Docker'da başlatmaz |
| `./dev update [servis...] [--ref <ref>]` | Branch'in son commit'ini çeker, train/device'ı yeniden derler ve yeniler |
| `./dev build [servis...] [--ref <ref>]` | Aynısı, container'ları yenilemeden |
| `./dev env <servis>` | Servisi makinende çalıştırmak için env'leri yazar |
| `./dev local <servis>` | Container'ı, senin process'in açık olmasa da kapalı tutar (açılış debug'ı) |
| `./dev docker <servis>` | `local`'i geri alır |
| `./dev status` | Ne nerede koşuyor, imajlar hangi commit'ten, son geçişler |
| `./dev logs [servis...]` | Container loglarını izler; `switch` neyi neden durdurdu/başlattı |
| `./dev down` | Yığını durdurur, veri kalır |
| `./dev reset` | Yığını durdurur ve veritabanını siler |

Servis adları kısaltılabilir: `train`, `device`, `user`, `report`, `ui`.

## Yapılandırma (`.env`)

- `COMPOSE_PROFILES`: train-service, device-service ve altyapı her zaman koşar. Diğerleri imajları
  hazır oldukça eklenir: `ui,user,report`. `local-minio` dev ortamının MinIO'su yerine burada bir
  MinIO koşturur (çevrimdışı çalışmak için).
- `REGISTRY` ve `*_TAG`: diğer repoların imajları.
- `KEYCLOAK_ISSUER_URI`: dev ortamının Keycloak realm'i.
- `TRAIN_WATERFALL_STORAGE_*`: dev ortamının MinIO'su ve anahtarları.
- `TRAIN_DEVICE_KAFKA_GROUP`, `TRAIN_WATERFALL_STORAGE_FOLDER`: boş bırak, kullanıcı adından üretilir
  (aşağıda).
- `DEVICE_MANAGEMENT_REF`, `TRAIN_SERVICE_REF`, `DEVICE_SERVICE_REF`: Docker'daki train/device'ın
  derlendiği branch (yukarıda).
- Portlar: makinende 80, 5432, 9092 gibi bir port doluysa buradan değiştir; `./dev env` yeni
  adresleri yazar.
- `*_LOCAL_PORT`: servisin makinende dinlediği port. Gateway ve switch ikisi de buna bakar.
- `SWITCH_GRACE`: makinendeki port kaç saniye kapalı kalınca Docker'daki kopya başlar (20).

`.env` git'e girmez; anahtarlar orada kalır.

## Keycloak ve MinIO: dev ortamınınki

- **Keycloak:** dev ortamındaki client'ın redirect URI ve web origins listesinde `http://localhost/*`
  olmalı. Mevcut client'a dokunmamak için ayrı bir `*-local` client önerilir.
  - Servisler token'daki issuer'ı (`iss`) doğrular. `KEYCLOAK_ISSUER_URI` tarayıcının gördüğü adres
    olmalı ve hem container'lardan hem makinenden erişilebilmeli.
  - Kullanıcılar ve roller ortaktır.
  - train-service ve device-service'te kimlik doğrulama bugün kapalı.
- **MinIO:** train-service waterfall kayıtlarını oraya yazar.
  - Her geliştiricinin kendi klasörü var: `waterfall-local-<kullanıcı>`. Dev ortamının kendi
    kayıtları `waterfall/` altında kalır; seninkileri bu prefix'i silerek temizleyebilirsin.
  - Yalnız bu prefix'lere yazabilen ayrı bir access key yeterli.
  - Resim linkleri MinIO'nun adresiyle imzalanır; dev MinIO'nun adresi tarayıcıdan açılabildiği
    için linkler çalışır.

## Cihazlar

Cihaz bir `ip:port`'tur; ister başka bir makinede ister senin makinende koşan bir simülatör olsun.
train-service cihaza API'den kaydedildiğinde bağlanır (`POST /train/api/devices`).

- **Kendi consumer group'un:** her geliştiricinin cihaz broker'ında kendi group'u var
  (`train-service-inbound-local-<kullanıcı>`). Ortak ortamın ve diğer geliştiricilerin cihaz akışını
  almazsın, onlar da seninkini almaz. Docker'daki ve IDE'deki train-service aynı group'u kullanır;
  geçişte akış kaldığı yerden devam eder.
- **Makinende koşan simülatör:** cihaz adresi olarak `localhost` verme. Docker'daki train-service
  için `localhost` container'ın kendisidir. Makinenin LAN IP'sini ver; simülatörün broker'ı da bu
  adresi ilan etmeli (advertised listener).
- **`TRAIN_ONLY_TRAIN_IDS`'i burada kullanma.** O, ortak ortamın veritabanına bağlanan instance
  içindir. Burada cihazın akışını kendi group'unda ayrı alıyorsun.

## Şema değişince

Projede incremental migration yok (fresh-install kuralı): şema değişince veritabanı sıfırdan
kurulur. Şeması farklı bir branch'e `./dev update` ile geçince de böyledir: servis Liquibase
checksum'ı uyuşmadığı için açılmaz.

```bash
./dev reset
./dev up
```

## Örnek servisler

UI, user-service ve report-service örnek olarak tanımlı. Gerçek değerleri şu yerlere girer; hepsi
`SAMPLE` diye işaretli:

- `compose.yaml`: imaj, env, bağımlılıklar.
- `Caddyfile`: servisin makinede dinlediği port ve container portu.
- `dev`: `./dev env` çıktısı (servisin okuduğu env'ler).
- `.env`: `REGISTRY`, tag'ler; profilini `COMPOSE_PROFILES`'a ekle.

## Sorun giderme

- **502:** servis ne Docker'da ne makinende koşuyor. Kontrol için `./dev status`. Yerel process'i
  yeni kapattıysan Docker'daki kopya `SWITCH_GRACE` + açılış süresi kadar sonra gelir.
- **Container kendiliğinden durdu ya da başladı:** switch'in işi; nedeni `./dev logs switch`'te.
  Makinende o portta başka bir şey dinliyorsa switch onu servis sanar: portu `.env`'de değiştir.
- **`./dev update` "cannot fetch" diyor:** ref adı yanlış ya da `device-management` checkout'unda
  `git fetch` yetkin yok. `./dev up` var olan imajla açılmaya devam eder.
- **Gateway makinendeki process'e ulaşamıyor (Linux):** servis `0.0.0.0`'da dinlemeli (Spring
  Boot'un varsayılanı). Güvenlik duvarı (ör. ufw) Docker ağından makineye gelen bağlantıyı
  engellemiyor olmalı.
- **80 portu dolu:** `.env`'de `GATEWAY_PORT`.
- **Lokal servis altyapıya bağlanamıyor:** `./dev status` ile altyapı container'larının koştuğunu
  kontrol et; port değiştirdiysen `./dev env <servis>` ile env'leri yeniden al.
