# device-management workspace

> Rıhtım ile çalışan örnek workspace: `rihtim -C examples/device-management up` ya da uygulamada Workspaces → dm-dev. Gateway artık Traefik (eskiden Caddy); davranış aynı.

Lokal geliştirme ortamı. Bütün servisler Docker'da, tek bir adresin (`http://localhost`) arkasında
koşar. Üzerinde çalıştığın servisi IDE'den başlatırsın: istekler kendiliğinden ona gider ve
Docker'daki kopyası durur. Kapatınca Docker'daki kopyası kendiliğinden geri gelir. Ne proxy ayarına
ne UI'ın adresine dokunulur; bir servisi yerele almak için komut çalıştırmak gerekmez.

İki araçla yönetilir; ikisi aynı işi yapar:

- **rihtim-desktop**: masaüstü uygulaması. Servisler ve nerede koştukları, loglar, start/stop,
  env'ler, branch'ten güncelleme, yapılandırma ve bildirimler.
- **rihtim**: aynısının komut satırı.

Hangi servislerin koştuğu, nasıl derlendiği, gateway'de hangi path'e bağlandığı ve env'leri tek
dosyada tanımlıdır: **`rihtim.yaml`**. Servis eklemek ya da değiştirmek için onu düzenlersin
(uygulamada: Configuration). Compose dosyası ve gateway ayarı ondan üretilir (`.rihtim/generated`).

```bash
rihtim up             # her şey Docker'da, main'in son commit'inden
rihtim env train      # IDE'ye verilecek env'ler; sonra train'i IDE'den başlat, gerisi kendiliğinden
rihtim update         # Docker'daki train/device'ı branch'in son commit'ine güncelle
```

## Gereksinimler

- Docker: Windows ve macOS'ta Docker Desktop, Linux'ta Docker Engine. Compose 2.20 ya da üstü
  (`docker compose version`).
  - **Windows:** Docker Desktop WSL 2 backend'iyle, Linux container'ları modunda.
- git: `device-management` reposu bu reponun yanında (`../device-management`). Başka yerdeyse
  `.env`'de `DEVICE_MANAGEMENT_DIR`. İmajlar bu checkout üzerinden, onun `origin`'inden ve senin git
  kimliğinle çekilir.
- Masaüstü uygulaması için:
  - **Windows:** WebView2 (Windows 10/11'de yüklü gelir).
  - **Linux:** `libwebkit2gtk-4.1` ve `libgtk-3`.
- Dev ortamına erişim (Keycloak ve MinIO oradan kullanılır, aşağıda).

bash ya da başka bir araç gerekmez; rihtim tek bir dosyadır.

## Kurulum

```bash
git clone https://github.com/chtcngz/device-management.git
git clone https://github.com/chtcngz/device-management-dev-env.git
```

Binary'ler: reponun **Releases** sayfasında platform başına bir zip var (`rihtim-windows-amd64.zip`
vb.); içinde `rihtim` ve `rihtim-desktop`. Bir `v*` tag'i push'lanınca CI üretir. Tag'siz bir
derleme için: Actions → build → Run workflow; binary'ler koşunun artifact'larında. Zip'i `device-management-dev-env` klasörüne açarsan iki araç da workspace'i
kendiliğinden bulur. Başka yere açarsan:

- masaüstü uygulaması ilk açılışta klasörü sorar ve hatırlar;
- `rihtim`'e `-C <klasör>` ya da `RIHTIM_HOME` ortam değişkeni verilir.

Kaynaktan derlemek istersen (Go 1.26):

```bash
go build -o bin/rihtim ./cmd/rihtim           # ./dev ve dev.cmd bunu kullanır
go build -tags desktop,production -ldflags "-H windowsgui" -o bin/rihtim-desktop.exe ./cmd/rihtim-desktop   # Windows
go build -tags desktop,production,webkit2_41 -o bin/rihtim-desktop ./cmd/rihtim-desktop                       # Linux
CGO_LDFLAGS="-framework UniformTypeIdentifiers" go build -tags desktop,production -o bin/rihtim-desktop ./cmd/rihtim-desktop   # macOS
```

Windows'ta exe'nin ikonu ve manifest'i (yüksek DPI ekranda keskin görüntü) derlemeden önce üretilir:
`cmd/rihtim-desktop` içinde `go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json
--out rsrc`. CI bunu kendisi yapar.

İlk çalıştırmada:

- `.env` `.env.example`'dan oluşturulur. İçindeki `SAMPLE` değerleri gerçekleriyle değiştir.
- `rihtim up` (uygulamada **Start all**) train-service ve device-service imajlarını `main`'in son
  commit'inden derler. Bu ilk seferde birkaç dakika sürer.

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

## Masaüstü uygulaması

Solda servisler grup grup listelenir. Renk servisin nerede cevap verdiğini söyler:

| Renk | Anlamı |
|---|---|
| yeşil | Docker'da koşuyor |
| mavi | senin makinende koşuyor (gateway ona gönderiyor, container'ı durdu) |
| sarı | makinene sabitlendi ama henüz açılmadı / açılıyor |
| kırmızı | container düştü |
| gri | sen durdurdun ya da hiç başlatılmadı; kesik çizgi: kapalı (stack'te değil) |

Bir servise tıklayınca:

- **Üst kısım:** nerede koştuğu, container durumu, imajın hangi branch ve commit'ten derlendiği,
  CPU/bellek. Düğmeler: Start/Stop, Restart, Update, **Keep on my machine** (açılış debug'ı için,
  aşağıda), Turn off.
- **Logs:** canlı log, seviyeye göre renkli (IntelliJ'deki gibi); filtre (Ctrl+F), yalnız
  hata/uyarı, takip, satır kaydırma, dosyaya kaydetme. Son 1000 satırla açılır, yukarı
  kaydırdıkça eskileri gelir (en çok 20.000 satır). Container yeniden başlayınca kendiliğinden
  yeniden bağlanır.
- **Environment:**
  - *In Docker:* container'ın env'leri. Değiştirip **Apply** dersen container yeniden yaratılır.
    Değişiklik `rihtim.yaml`'a değil senin durumuna (`.rihtim/state.json`) yazılır; **reset** ile geri
    alınır.
  - *On your machine:* servisi IDE'den çalıştırmak için env'ler. **Copy as .env**, **Copy for
    IntelliJ** (run configuration'daki Environment variables alanına yapıştırılır) ya da dosya.
- **Build:** hangi ref'ten derleneceği. **Load branches** origin'deki branch'leri getirir; birini
  seçip **Update from it** dersen derlenir, başarılı olursa o servisin ref'i olarak kalır. Derleme
  çıktısı canlı akar.

Altta:

- **Activity:** bu pencerenin yaptığı her işlem ve tam çıktısı. Uzun bir derleme iptal edilebilir.
- **Configuration:**
  - `rihtim.yaml` ve `.env` editörü. Kaydetmeden önce birlikte doğrulanır.
  - Bildirimleri açıp kapatma, workspace değiştirme ve **Delete data** (veritabanını silip sıfırdan
    kurmak).

Bildirimler (Windows bildirim merkezi) şunlarda gelir:

- bir servis makinene ya da Docker'a geçtiğinde;
- bir container beklenmedik biçimde düştüğünde;
- bir derleme/güncelleme bittiğinde ya da bir işlem başarısız olduğunda.

## Docker'daki servisler hangi koddan: branch

train-service ve device-service'in imajları `device-management`'ın bir branch'inden (ya da tag,
commit) derlenir. Varsayılan `.env`'de:

```bash
DEVICE_MANAGEMENT_REF=main        # ikisi de buradan
TRAIN_SERVICE_REF=                # yalnız train başka bir branch'ten (boş: yukarıdaki)
DEVICE_SERVICE_REF=
```

- `rihtim update` branch'in **son commit'ini** çeker, imajları yeniden derler ve container'ları
  yeniler. Kod değişmediyse derleme önbellekten gelir.
- Bir servisi kalıcı olarak başka bir ref'e almak: uygulamada Build sekmesi ya da `rihtim ref train
  feature/x`. `.env`'e dokunmaz; `rihtim ref train --reset` geri alır.
- Tek seferlik başka bir ref: `rihtim update train --ref feature/x`.
- `.` ref'i checkout'un **çalışma kopyasını** olduğu gibi derler (commit'lenmemiş değişiklikler
  dahil).
- `rihtim up` var olan imajları kullanır, yalnız olmayanı derler. Güncellemek `update`'in işi.
- Hangi imajın hangi commit'ten derlendiği: `rihtim status`. İmaj seçilen ref'ten eskiyse orada
  ve uygulamada görünür.

Çekme işi `device-management` checkout'unda `git fetch` ile yapılır; commit `.rihtim/src/<servis>`
altına temiz olarak çıkarılır, satır sonları LF olarak (Windows'taki `core.autocrlf` Linux
container'ındaki derlemeyi bozmasın diye). Checkout'taki branch'in ve dosyaların değişmez.
`origin`'e ulaşılamazsa checkout'ta o ref varsa ondan, uyarıyla derlenir.

## Bir servisi lokalde geliştirmek

Örnek olarak train-service:

1. Env'leri al. Uygulamada train → Environment → *On your machine*; komut satırında `rihtim env
   train`. Aynı env'ler `.rihtim/env/train-service.env` dosyasına da yazılır (IntelliJ EnvFile
   eklentisi, VS Code).
2. IDE'de train-service'in run configuration'ına bu env'leri ver. IntelliJ'de: Run/Debug
   Configurations → Environment variables alanına **Copy for IntelliJ** ile kopyaladığını yapıştır.
   Port: 8082.
3. Run ya da Debug. Port açıldığı anda:
   - Gateway UI'dan ve diğer servislerden gelen istekleri senin process'ine gönderir; breakpoint'ler
     çalışır.
   - Docker'daki train-service ~2 sn içinde durur. Uygulamada train maviye döner.
4. İşin bitince IDE'de durdur. Port 20 sn kapalı kalınca Docker'daki train-service yeniden başlar;
   açılışıyla birlikte ~30 sn sonra istekler ona gider. Arada gateway 502 döner.

train-service ve device-service'i aynı anda IDE'den çalıştırabilirsin; her biri ayrı ayrı
yönlendirilir.

**Breakpoint'te beklerken** process portunu açık tutar: istekler ona gider ve bekler; Docker'daki
kopya başlamaz.

**Açılışı debug ediyorsan** (port henüz açılmadan durduğun yer), Docker'daki kopya o arada koşmaya
devam eder. Öncesinde **Keep on my machine** (`rihtim local train`): container durur ve sen geri
alana kadar (`rihtim docker train`) kapalı kalır.

**Bir servisi durdurursan** (Stop / `rihtim stop`) switch onu yeniden başlatmaz; Start ya da
`rihtim up` ile geri gelir.

### Windows'ta

- İlk kez IDE'den bir servis başlattığında Windows Güvenlik Duvarı `java.exe` için izin isteyebilir.
  **İzin ver** (özel ağlar yeter): gateway ve switch container'dan senin process'ine bu yoldan
  ulaşır. Reddedersen gateway onu göremez ve Docker'daki kopya durmaz.
- 80 portu doluysa (IIS, başka bir proxy) `.env`'de `GATEWAY_PORT=8080`.
- `.rihtim/env/*.env` dosyaları ve rihtim'in ürettiği her şey LF satır sonludur; Windows araçları
  sorunsuz okur.

### Nasıl çalışıyor

İki parça, ikisi de `rihtim.yaml`'dan üretilir:

- **Gateway (Caddy)** her servisi önce senin makinende (`host.docker.internal:<local_port>`), orada
  yoksa Docker'da arar. Makinedeki port bağlantıyı reddedince aynı istek container'a denenir. İkisi
  birden açıksa öncelik makinendekindedir.
- **Switch** (`switch` container'ı, `internal/generate/switch.sh`) her 2 sn'de `switch: true`
  servislerin makinendeki portlarına bakar. Port açıksa servisin container'ını durdurur; port
  `SWITCH_GRACE` (20 sn) boyunca kapalı kalınca container'ı yeniden başlatır. Bekleme, IDE'de
  yeniden başlatmanın arasında container'ın açılıp kapanmasını önler. Sabitlenen (`local`) ve senin
  durdurduğun servislere dokunmaz. Ne yaptığını ve nedenini loglar: `rihtim logs switch`.

Docker'daki kopyanın durması gerekiyor, çünkü gateway yalnız HTTP isteklerini yönlendirir. İkisi
birden açık kalırsa servisin Kafka'daki işini paylaşırlar: cihaz sahipliği, consumer group'lar ve
outbox relay'leri. Debug ettiğin olay Docker'dakine düşebilir.

Switch, container'ları durdurup başlatabilmek için Docker socket'ini kullanır. Yalnız bu yığının
(`dm-dev` projesi) container'larına dokunur.

## UI'ı lokalde geliştirmek

UI'ın dev server'ını `UI_LOCAL_PORT` (varsayılan 5173) portunda başlat ve `http://localhost`'u aç.
Gateway `/`'u önce dev server'a, o yoksa UI container'ına gönderir. UI kapalıyken (imajı henüz yok)
de dev server'ı yönlendirilir. API çağrıları aynı adresten (`/train/...`, `/device/...`) gittiği için
CORS ya da proxy ayarı gerekmez. Hot reload çalışır.

- **Linux'ta** dev server'ın yalnız `localhost`'ta değil, bütün arayüzlerde dinlemesi gerekir
  (Vite'ta `--host`); yoksa gateway container'dan ona ulaşamaz.
- **Hot reload bağlanmıyorsa** (Vite): `server.hmr.clientPort: 80` (ya da `GATEWAY_PORT`).
- UI switch'te değil: container'ı kendi başına iş yapmaz; dev server açıkken gateway zaten onu
  tercih eder.
- UI container'ının imajı: `.env`'de `UI_TAG` (CI'ın branch başına ürettiği tag neyse).

## Komutlar

| Komut | Ne yapar |
|---|---|
| `rihtim up [servis...]` | Yığını (ya da servisleri) başlatır; imajı olmayanı derler. Makinende koşanı Docker'da başlatmaz |
| `rihtim down` | Yığını durdurur, veri kalır |
| `rihtim reset [-y]` | Yığını durdurur ve veritabanını siler |
| `rihtim status` | Ne nerede koşuyor, imajlar hangi commit'ten |
| `rihtim start\|stop\|restart <servis>` | Durdurulan servis durdurulmuş kalır: switch başlatmaz |
| `rihtim update [servis...] [--ref <ref>]` | Son commit'ten yeniden derler (imajlıysa yeniden çeker) ve yeniler |
| `rihtim build [servis...] [--ref <ref>]` | Aynısı, container'ları yenilemeden |
| `rihtim ref <servis> [<ref> \| --reset]` | Servisin bundan sonra derleneceği ref |
| `rihtim branches <servis>` | Servisin reposundaki branch'ler |
| `rihtim enable\|disable <servis>` | Servisi yığına ekler ya da çıkarır |
| `rihtim logs [-n <satır>] [--no-follow] [servis...]` | Container logları; `switch` neyi neden durdurdu/başlattı |
| `rihtim env <servis> [--intellij]` | Servisi makinende çalıştırmak için env'ler |
| `rihtim local <servis>` | Container'ı, senin process'in açık olmasa da kapalı tutar (açılış debug'ı) |
| `rihtim docker <servis>` | `local`'i geri alır |
| `rihtim check` | `rihtim.yaml` ve `.env`'i doğrular |
| `rihtim generate` | Compose dosyasını ve gateway ayarını yazar (`.rihtim/generated`) |

Servis adları kısaltılabilir: `train`, `device`, `user`, `report`, `ui`. Kaynaktan çalışıyorsan
`./dev <komut>` (Windows'ta `dev <komut>`) aynı şeydir.

## Yapılandırma

### `rihtim.yaml`: servisler (commit'lenir, herkesin)

Dosyanın başındaki yorum her alanı anlatır. Özet:

```yaml
services:
  train-service:
    short: train                 # komutlarda ve uygulamada kısa ad
    group: device-management     # uygulamadaki başlık
    build:                       # ya da image: <imaj>
      repo: device-management    # repos altında: checkout'un yeri ve varsayılan ref
      builder: maven-module      # builders altında ortak Dockerfile; ya da dockerfile: <repo içindeki yol>
      args: {MODULE: train-service}
    port: 8082                   # container'da dinlediği port
    local_port: 8082             # makinende dinlediği port; gateway önce onu dener
    route: /train                # gateway öneki
    switch: true                 # makinende koşarken container'ı durur
    env: {...}                   # container'ın env'leri
    host_env: {...}              # makinende koşarken env'ler
    compose: {...}               # compose'un geri kalanı olduğu gibi: ports, volumes, depends_on, healthcheck...
```

- Değerler compose gibi açılır: `${VAR}`, `${VAR:-varsayılan}`, `$$` (düz `$`). Değişkenler sırayla
  ortam değişkenlerinden, `.env`'den ve `DEVELOPER`'dan (kullanıcı adın, group/klasör adlarına uygun
  hale getirilmiş) gelir.
- `enabled: false` servis yığında yer almaz; uygulamadan ya da `rihtim enable` ile açılır.
- **Yeni servis eklemek:** `services` altına bir blok; `rihtim check` doğrular, `rihtim up <servis>`
  başlatır. Başka bir reponun servisini derlemek için `repos` altına reposunu ekle.
- **Şirket proxy'si TLS'i açıyorsa** (Maven `PKIX` hatası): builder'a CA'ları verin:
  `contexts: {cacerts: <dizin>}` ve Dockerfile'da `COPY --from=cacerts ...`.

### `.env`: senin değerlerin (commit'lenmez)

- `DEVICE_MANAGEMENT_DIR`, `DEVICE_MANAGEMENT_REF`, `TRAIN_SERVICE_REF`, `DEVICE_SERVICE_REF`
  (yukarıda).
- `REGISTRY` ve `*_TAG`: diğer repoların imajları.
- `KEYCLOAK_ISSUER_URI`: dev ortamının Keycloak realm'i.
- `TRAIN_WATERFALL_STORAGE_*`: dev ortamının MinIO'su ve anahtarları.
- `TRAIN_DEVICE_KAFKA_GROUP`, `TRAIN_WATERFALL_STORAGE_FOLDER`: boş bırak, kullanıcı adından
  üretilir (aşağıda).
- Portlar: makinende 80, 5432, 9092 gibi bir port doluysa buradan değiştir.
- `*_LOCAL_PORT`: servisin makinende dinlediği port. Gateway ve switch ikisi de buna bakar.
- `SWITCH_GRACE`: makinendeki port kaç saniye kapalı kalınca Docker'daki kopya başlar (20).

### `.rihtim/`: rihtim'in (commit'lenmez)

- `state.json`: senin değişikliklerin (sabitlenen ve durdurulan servisler, ref'ler, env
  değişiklikleri, açılan/kapanan servisler).
- `generated/`: compose dosyası, Caddyfile, switch.sh.
- `src/`: derlenen commit'lerin çıktısı; `env/`: IDE env dosyaları.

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
  - Çevrimdışı: `rihtim enable minio` ve `.env.example`'daki ayarlar.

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
kurulur. Şeması farklı bir branch'e `update` ile geçince de böyledir: servis Liquibase checksum'ı
uyuşmadığı için açılmaz. Uygulamada Configuration → **Delete data**, sonra **Start all**; ya da:

```bash
rihtim reset
rihtim up
```

## Örnek servisler

UI, user-service ve report-service `rihtim.yaml`'da örnek olarak tanımlı ve kapalı. Gerçek imaj,
port ve env'leri oraya, `REGISTRY` ile tag'leri `.env`'e girer; sonra uygulamadan ya da `rihtim
enable <servis>` ile açılır.

## Sorun giderme

- **Uygulama "Docker does not answer" diyor:** Docker Desktop açık değil ya da henüz başlamadı.
  Açılınca uyarı kendiliğinden kalkar.
- **502:** servis ne Docker'da ne makinende koşuyor. Kontrol için `rihtim status` ya da uygulamadaki
  renk. Yerel process'i yeni kapattıysan Docker'daki kopya `SWITCH_GRACE` + açılış süresi kadar
  sonra gelir.
- **Container kendiliğinden durdu ya da başladı:** switch'in işi; nedeni `rihtim logs switch`'te.
  Makinende o portta başka bir şey dinliyorsa switch onu servis sanar: portu `.env`'de değiştir.
- **`update` "cannot fetch" diyor:** ref adı yanlış ya da `device-management` checkout'unda
  `git fetch` yetkin yok. Var olan imajla açılmaya devam edilir.
- **Gateway makinendeki process'e ulaşamıyor:**
  - Windows: güvenlik duvarında `java.exe`'ye izin (yukarıda).
  - Linux: servis `0.0.0.0`'da dinlemeli (Spring Boot'un varsayılanı) ve güvenlik duvarı (ör. ufw)
    Docker ağından gelen bağlantıyı engellememeli.
- **80 portu dolu:** `.env`'de `GATEWAY_PORT`.
- **Lokal servis altyapıya bağlanamıyor:** altyapı container'larının koştuğunu kontrol et; port
  değiştirdiysen env'leri yeniden al.
