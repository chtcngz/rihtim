# device-management-dev-env

Lokal geliştirme ortamı. Bütün servisler Docker'da, tek bir adresin (`http://localhost`) arkasında
koşar. Üzerinde çalıştığın servisi IDE'den başlatırsın; UI'dan ve diğer servislerden gelen istekler
kendiliğinden ona gider. Ne proxy ayarına ne UI'ın adresine dokunulur.

```bash
./dev up             # her şey Docker'da
./dev local train    # Docker'daki train-service durur; train'i IDE'den başlat
./dev docker train   # iş bitince train tekrar Docker'da
```

## Gereksinimler

- Docker: macOS ve Windows'ta Docker Desktop, Linux'ta Docker Engine. Compose 2.20 ya da üstü
  (`docker compose version`).
- bash: macOS'un kendi bash'i yeter; Windows'ta Git Bash ya da WSL.
- `device-management` reposu bu reponun yanında (`../device-management`). Başka yerdeyse `.env`'de
  `DEVICE_MANAGEMENT_DIR`.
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
- train-service ve device-service imajlarını `device-management` kodundan derler. Bu ilk seferde
  birkaç dakika sürer.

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

## Bir servisi lokalde geliştirmek

Örnek olarak train-service:

```bash
./dev local train
```

1. Docker'daki train-service durur.
2. Makinende çalıştırmak için gereken env'ler ekrana ve `.dev/train-service.env` dosyasına yazılır.
3. IDE'de train-service'in run configuration'ına bu dosyayı ver. IntelliJ'de: Run/Debug
   Configurations → Environment variables → dosyadan yükle (ya da EnvFile eklentisi). Port: 8082.
4. Run ya da Debug. UI'dan gelen istekler artık senin process'ine gelir; breakpoint'ler çalışır.

Bitince:

```bash
./dev docker train
```

IDE'deki process'i de durdur; açık kalırsa gateway isteklere onu kullanmaya devam eder.

Hangi servisin nerede koştuğu: `./dev status`.

### Nasıl çalışıyor

Gateway (Caddy) her servisi önce senin makinende (`host.docker.internal:<port>`), orada yoksa
Docker'da arar:
- Process'in açıksa istekler ona gider.
- Kapanınca istekler kesintisiz Docker'dakine döner; makinedeki port reddedince aynı istek
  container'a denenir.
- İkisi birden açıksa öncelik makinendekindedir.

`./dev local` Docker'daki kopyayı yine de durdurur: ikisi birden açık kalırsa servisin Kafka'daki
işini paylaşırlar ve debug ettiğin olay Docker'dakine düşebilir.

## Komutlar

| Komut | Ne yapar |
|---|---|
| `./dev up` | Yığını başlatır; lokalde çalıştırdığın servisleri Docker'da başlatmaz |
| `./dev local <servis>` | Servisi kendin çalıştırırsın: container durur, gereken env'ler yazılır |
| `./dev docker <servis>` | Servis Docker'a döner |
| `./dev env <servis>` | Servisi makinende çalıştırmak için env'leri yeniden yazar |
| `./dev status` | Ne nerede koşuyor; lokal servisin portu açık mı |
| `./dev logs [servis...]` | Container loglarını izler |
| `./dev build [servis...]` | train-service ve device-service imajlarını yeniden derler |
| `./dev down` | Yığını durdurur, veri kalır |
| `./dev reset` | Yığını durdurur ve veritabanını siler |

Servis adları kısaltılabilir: `train`, `device`, `user`, `report`, `ui`.

`device-management`'taki kod değişince Docker'daki kopyayı güncellemek için `./dev build` ve ardından
`./dev up`.

## Yapılandırma (`.env`)

- `COMPOSE_PROFILES`: train-service, device-service ve altyapı her zaman koşar. Diğerleri imajları
  hazır oldukça eklenir: `ui,user,report`. `local-minio` dev ortamının MinIO'su yerine burada bir
  MinIO koşturur (çevrimdışı çalışmak için).
- `REGISTRY` ve `*_TAG`: diğer repoların imajları.
- `KEYCLOAK_ISSUER_URI`: dev ortamının Keycloak realm'i.
- `TRAIN_WATERFALL_STORAGE_*`: dev ortamının MinIO'su ve anahtarları.
- `TRAIN_DEVICE_KAFKA_GROUP`, `TRAIN_WATERFALL_STORAGE_FOLDER`: boş bırak, kullanıcı adından üretilir
  (aşağıda).
- Portlar: makinende 80, 5432, 9092 gibi bir port doluysa buradan değiştir; `./dev env` yeni
  adresleri yazar.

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
kurulur.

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

- **502:** servis ne Docker'da ne makinende koşuyor. Kontrol için `./dev status`.
- **Gateway makinendeki process'e ulaşamıyor (Linux):** servis `0.0.0.0`'da dinlemeli (Spring
  Boot'un varsayılanı). Güvenlik duvarı (ör. ufw) Docker ağından makineye gelen bağlantıyı
  engellemiyor olmalı.
- **80 portu dolu:** `.env`'de `GATEWAY_PORT`.
- **Lokal servis altyapıya bağlanamıyor:** `./dev status` ile altyapı container'larının koştuğunu
  kontrol et; port değiştirdiysen `./dev env <servis>` ile env'leri yeniden al.
