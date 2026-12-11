# ⚓ Rıhtım

Docker compose projelerin için workspace yöneticisi. Bir compose projesini verirsin, Rıhtım ondan bir
**workspace** çıkarır: bütün servisler Docker'da, tek bir gateway'in (Traefik) arkasında koşar;
üzerinde çalıştığın servisi IDE'den başlattığında istekler kendiliğinden ona gider, Docker'daki kopyası
durur. Workspace'i zip olarak başka makineye taşırsın ya da Rıhtım'sız çalışan düz bir compose
projesine çevirirsin.

İki araç, aynı işi yapar:

- **rihtim-desktop**: masaüstü uygulaması. Workspace listesi, import sihirbazı, servisler, loglar,
  env'ler ve env dosyaları, build'ler, export.
- **rihtim**: aynısının komut satırı.

```bash
rihtim import ~/projects/golge-stack     # compose projesinden workspace (rihtim.yaml yanına yazılır)
rihtim -C golge-stack up                 # her şey Docker'da, Traefik'in arkasında
rihtim -C golge-stack export zip golge.zip   # başka makineye
rihtim import golge.zip                  # ...orada
```

## Import: compose projesinden workspace

`rihtim import <klasör | compose dosyası | bundle.zip>` ya da uygulamada
**Workspaces → ＋ New workspace…**.

Okunanlar, docker compose'un okuduğu gibi:

- Klasördeki **bütün compose dosyaları** (`docker-compose.yml`, `ymls/*.yml`, ... iki seviye derine
  kadar `services:` olan her YAML). Hangilerinin alınacağı ve hangilerinin servislerinin **açık**
  başlayacağı seçilir (varsayılan: ana dosyanınkiler açık, diğerleri kapalı; uygulamadan tek tek açılır).
  Birden fazla dosya `docker compose -f a -f b` gibi birleştirilir.
- YAML anchor'ları ve merge key'leri (`<<: *infra-env`), `include:`, `extends:`.
- `env_file` → `env_files` (uygulamada düzenlenir), `environment` → `env`.
- Bind mount'lar (`./imports/initdb:/docker-entrypoint-initdb.d`), named volume'lar, network'ler,
  `depends_on`, `healthcheck`, `command`... `compose:` altında olduğu gibi.
- `profiles` olan servisler kapalı gelir. `build:` → klasör bir git reposundaysa `repos` altına
  alınır (çalışma kopyası derlenir, uygulamadan branch seçilebilir), değilse klasörden düz build.
- **Traefik:** projenin `traefik` servisi gateway'e dönüşür. Static config'i (command argümanları,
  `TRAEFIK_*` env'leri ya da mount edilen `traefik.yml`), entry point'leri (`kafka :8098` gibi), port'ları,
  mount'ları, dynamic config dosyaları ve dashboard'u korunur. Servislerin `traefik.*` label'ları
  (TCP router'lar, Host kuralları, TLS) aynen çalışır. `:80` entry point'inde düz bir
  `PathPrefix(`/x`)` router'ı (en fazla aynı prefix'in stripprefix'i ile) **route**'a çevrilir: o
  servis artık IDE'ye yönlendirilebilir.

Nereye yazılır:

- **Yeni workspace** (varsayılan): proje, workspaces klasöründe yeni bir klasöre kopyalanır
  (`Belgeler\Rihtim\<ad>`; doluysa `<ad>-2`; `--to <klasör>` ile başka yer). Kopyalanan: projenin
  tamamı; `.git`, `node_modules`, `.idea`, `.gradle`, `.venv`, eski `.rihtim/` ve `rihtim.yaml` hariç.
  `rihtim.yaml` kopyaya yazılır. Uygulamadaki her düzenleme kopyaya gider, **asıl projeye dokunulmaz**.
  Build klasörleri ve git repoları kopyalanmaz, oldukları yerden okunur.
- **Yerinde** (`--in-place`, uygulamada "This folder itself"): `rihtim.yaml` compose
  dosyasının yanına. Bundan sonra uygulamadaki düzenlemeler projenin kendi dosyalarını değiştirir.

`--dry-run` yazılacak `rihtim.yaml`'ı gösterir, `--json` planı JSON olarak verir.

## Uygulamada bir servis

Servise tıklayınca sekmeler:

| Sekme | Ne var |
|---|---|
| Logs, Environment, Build/Image | Loglar, env'ler (hangisi hangi dosyadan), derleme |
| **Files** | IntelliJ'deki proje ağacı gibi: servisin okuduğu workspace dosyaları, yani `env_files` ve bind mount'lar (`./imports/jasper/jasper.sh → /jasper.sh`, mount edilen klasörlerin içi). Klasörler açılıp kapanır, tıklanan dosya açılır. Metin dosyaları (yml, properties, sh, conf, sql, env...) renkli ve satır numaralı bir editörde düzenlenir (Ctrl+S); dosya yerinde yazılır, container hemen görür. Zip gibi ikili dosyalar **Replace…** ile değiştirilir. **＋** yeni dosya ekler: mount edilen bir klasöre, yeni bir mount olarak ya da yeni env dosyası olarak. Workspace dışındaki dosyalar salt okunurdur |
| **YAML** | Servisin `rihtim.yaml`'daki kendi bölümü, düzenlenebilir (dosyanın geri kalanına dokunulmaz; kaydetmeden önce bütün dosya doğrulanır). Yanında docker compose'a giden hâli (salt okunur) |

Gateway servisinin (kenar çubuğunda **traefik**) ayrıca **Traefik** sekmesi var: neyin nereden
ayarlandığı (static config, dynamic dosyalar, label'lar, route'lar, port/mount'lar), Rıhtım'ın route'ları
ve şu an nereye gittikleri, çalışan Traefik'in bütün router'ları ve entry point'leri (dashboard portu
varsa), **Apply** (static config değişince gateway'i yeniden kurar).

Bir kez çalışıp 0 ile çıkan servisler (`jasper-init` gibi) **Completed** görünür; her şey ayaktayken
**Start all** pasiftir.

CLI karşılıkları: `rihtim files <servis>`, `rihtim yaml <servis> [--compose]`, `rihtim traefik`.

## Uygulamada yeni workspace

Tek düğme: **Workspaces → ＋ New workspace…**. Neyden yapılacağı sorulur:

- **A folder:** klasörde (ya da üstünde) `rihtim.yaml` varsa o bir workspace'tir, doğrudan açılır. Yoksa
  compose projesi olarak import ekranı gelir.
- **A compose file or a bundle:** tek bir compose dosyası ya da başka makineden gelen `.zip`.
- **From `<açık workspace>`:** aşağıda.

Import ekranında proje adı compose projesidir, container'lar bu adla adlanır; aynı projeyi iki kez
çalıştırmak için başka bir ad verilir. Varsayılan, projeyi yeni bir klasöre kopyalamaktır; klasörün
kendisini workspace yapmak için **This folder itself** seçilir.

## Bir workspace'ten yenisini yapmak

Açık workspace'ten (base) yeni bir workspace türetilir: **＋ New workspace… → From `<ad>`**.
Servisler, dosyalar ve gateway base'inkilerdir, her seferinde base'den okunur (base'deki değişiklik
yenisinde de olur). Yeni workspace'in kendi compose projesi (kendi container'ları ve volume'leri, yani
kendi verisi), kendi profilleri ve environment'ı (`.rihtim/state.json`) ve isteğe bağlı farklı image
sürümleri vardır.
Klasöründe sadece küçük bir `rihtim.yaml` durur:

```yaml
base: C:\work\shop
project: shop-pg17
images:
  postgres: postgis/postgis:17-3.5
```

Base ile ondan türetilenler aynı portları yayınlar, aynı anda çalışamazlar. **Start all** başlamadan
önce portları tutan çalışan container'ları (hangi projeden olursa olsun) gösterir; **Stop those and
start** onları durdurup başlatır, **Start anyway** portu boş olanları başlatır.

## Workspace değiştirmek

Açık workspace çalışırken başka birine geçince Rıhtım önce sorar: geçiş eskisini durdurmaz, Docker'da
çalışmaya (portlarını, belleğini tutmaya) devam eder. Yeni workspace'in yayınlayacağı portları tutan
çalışan container'lar varsa (hangi projeden olursa olsun) port çakışması olarak listelenir. Seçenekler:
**Stop … and switch** (eskisini `compose stop` ile durdurur, container'lar silinmez; istenirse çakışan
diğer container'ları da), **Switch, leave it running** ya da **Cancel**.

## Docker ekranı

Sol alttaki **Docker**, workspace'ten bağımsız olarak tüm Docker engine'ini gösterir; Docker Desktop'a
gerek bırakmaz:

- **Overview:** canlı CPU ve bellek (son 3 dakikanın grafiğiyle), container sayıları, ağ trafiği,
  `docker system df` disk kullanımı (image, container, volume, build cache) ve her birinde ne kadar
  yer açılabileceği, tek tıkla temizlik; engine bilgisi; en çok kaynak kullanan container'lar.
- **This computer:** bilgisayarın kendisi: CPU (çekirdek çekirdek), bellek ve swap, ağ hızı, açık
  kalma süresi, sürücülerin doluluğu (Docker Desktop'ın disk imajının ne kadar yer tuttuğu dahil) ve
  en çok bellek kullanan süreçler.
- **Linux:** Docker Desktop gerekmez; Docker Engine yeter. Switch ve Traefik, engine'in socket'ini
  `docker context`'ten bulur (rootless kurulum dahil). Engine'in veri dizininin (ör. `/var/lib/docker`)
  durduğu bölüm de disk uyarılarında izlenir. IDE'de çalışan servisler `0.0.0.0`'da dinlemeli.
- **Disk uyarıları:** sistem sürücüsü ya da Docker imajının durduğu sürücü dolmak üzereyken (%15 ya da
  20 GB'ın altında boş alan) veya Docker 10 GB'tan fazla yer açabilecekken kenar çubuğunda, her
  ekranda sakin bir not çıkar; tıklayınca ilgili ekran açılır. Eşikler (uyarı ve hata için %
  ve GB) "⚙ Warnings" ile ayarlanır, 0 o kontrolü kapatır. Bir uyarı × ile gizlenir, kötüleşirse
  geri gelir. Docker menüsünün yanındaki nokta her zaman durumu gösterir: yeşil ✓, amber ya da kırmızı.
- **Containers:** her container, compose projesine göre gruplu; durdur/başlat/yeniden başlat/duraklat/
  sil, açık port'lar tıklanabilir bağlantı, loglar ve `inspect`.
- **Images:** boyut, kendine ait boyut, kullanan container'lar; yeniden pull, silme, dangling ve
  kullanılmayanları temizleme.
- **Volumes:** boyut, hangi container'ın kullandığı, compose projesi; kullanılmayanları silme.
- **Networks:** hangi container'ların bağlı olduğu; kullanılmayanları silme.
- **Terminal:** container içinde gerçek bir TTY (bash varsa bash, yoksa sh), sekmeli oturumlar.
  Ctrl+Shift+C/V kopyala-yapıştır, sağ tık panodakini yapıştırır, seçilen metin kendiliğinden kopyalanır, Ctrl +/− yazı boyutu, Ctrl+Tab oturumlar
  arasında gezer. Her servisin kendi sayfasında da bir **Terminal** sekmesi var. Terminal, Docker
  Engine API'sine doğrudan bağlanır (Windows'ta named pipe, diğerlerinde unix socket; `DOCKER_HOST`
  ya da aktif `docker context`).
- **Settings:** Docker Desktop'ın ayar penceresindekiler: oturum açılınca başlama, kendi penceresini açma,
  containerd image store, TCP 2375, Resource Saver, alt ağ, proxy, host networking, WSL entegrasyonu,
  Kubernetes, bildirimler, kullanım istatistiği; WSL'in CPU/bellek/swap'ı (`.wslconfig`) ve engine'in
  `daemon.json`'ı. Docker'ı başlatma, durdurma, yeniden başlatma da burada.
  - Değişiklikler toplanır, **Apply and restart…** hepsini bir kerede uygular: neyin değişeceğini ve kaç
    container'ın duracağını gösterip sorar; Docker'ı kapatır, dosyaları yazar, geri açar ve istenirse
    çalışan container'ları yeniden başlatır. Docker çalışırken yazılmaz: kendi ayar dosyasını ezer.
  - CPU/bellek/swap değişikliği bütün WSL'i durdurur (diğer Linux dağıtımları dahil); önce söylenir.
  - Dosyaların önceki hâli `%APPDATA%\rihtim\docker-backups` altında kalır (son 10 değişiklik).
  - Docker Desktop kurulu kalmalı; engine'i o çalıştırır. Yalnızca onun penceresinde kalanlar: oturum
    açma, disk imajını taşıma, builder'lar, eklenti kurma, güncelleme, fabrika ayarları.
  - Docker Desktop'sız Linux'ta yalnızca `daemon.json` ve servisin başlatılıp durdurulması vardır.

## Export

| | |
|---|---|
| `rihtim export zip <dosya.zip> [--with-env]` | Workspace ve kullandığı her dosya. `.env` girmez (sırlar), yerine değerleri boşaltılmış `.env.example`. `.rihtim/`, `.git`, `node_modules`, `target` girmez. Başka makinede `rihtim import dosya.zip` (ya da uygulamada New workspace) açar; `--name` ile yanına ikinci bir kopya kurulabilir. |
| `rihtim export compose <klasör>` | Rıhtım'sız çalışan düz compose projesi: üretilen compose dosyası (`rihtim-compose.yaml`, yollar göreli), gateway config'i, switch ve workspace dosyaları. `docker compose -f rihtim-compose.yaml up -d`. |

## Workspace'ler

Yeni workspace'ler **workspaces klasöründe** oluşturulur. Varsayılan yer Belgeler\Rihtim; Windows
Belgeler'i nerede tutuyorsa (OneDrive dahil) orası. Klasörü değiştirmek için:

- uygulamada **Workspaces → Change…**;
- CLI'da `rihtim workspaces home <klasör>`; varsayılana dönmek için `--default`.

`RIHTIM_WORKSPACES` ortam değişkeni bu ayarı ezer. Klasör OneDrive gibi senkronize bir yerdeyse
uygulama uyarır: mount edilen dosyalar "her zaman bu cihazda" tutulmalı.

Makinedeki workspace'ler kullanıcı config klasöründe listelenir (`%APPDATA%\rihtim\workspaces.json`).
`rihtim workspaces` listeler, `-C <isim>` bir workspace'i adıyla seçer. Her workspace'in kendi compose
projesi, gateway'i, durumu (`.rihtim/`) ve env'leri var; aynı anda birden fazlası koşabilir (port'ları
çakışmadıkça: `.env`'de `GATEWAY_PORT` vb.).

## Gateway: Traefik

`gateway.kind`: `traefik` (varsayılan), `caddy` (eski davranış) ya da `none`.

- Rıhtım Traefik'in static config'ini yazar (`.rihtim/generated/traefik/traefik.yml`): projenin kendi
  config'i + `gateway.static` + Rıhtım'ın ihtiyacı (Docker provider, rotalar için file provider).
- `rihtim.yaml`'daki route'ları **switch** container'ı yazar: her 2 sn'de servisin makinendeki
  portuna (`local_port`) bakar; açıksa route makinene, değilse container'a gider. Traefik dosyayı
  izler, değişiklik anında geçerli olur. Projenin kendi dynamic config dosyaları da yanına kopyalanır.
- `switch: true` olan serviste makinedeki süreç açıkken container durdurulur (Kafka consumer group'ları,
  outbox gibi işleri paylaşmasınlar diye).
- `dashboard_port` verilirse Traefik dashboard'u `http://localhost:<port>/dashboard/`. Rıhtım bunun için
  kendi entry point'ini ekler (`rihtim-api`, container'da `:18080`, sadece `127.0.0.1`'e açılır);
  projenin `api.insecure: false` ayarına dokunmaz. Traefik sekmesi router'ları buradan okur.
- Projenin Docker provider'ında `constraints` yoksa Rıhtım
  ``Label(`com.docker.compose.project`,`<proje>`)`` ekler: Traefik makinedeki başka compose
  projelerinin container'larını görmez.
- Bir route'un router'ı `router:` ile ayarlanır: entry point'ler (`websecure` gibi, `:80` olmayan
  projeler için şart), TLS (`true`, ya da `certresolver` / `options`), projenin dosyalarındaki
  middleware'ler (`simple-chain@file`). Linkler buna göre `https://` ve doğru portla gösterilir.

## `rihtim.yaml`

```yaml
project: golge-stack
gateway:
  kind: traefik
  port: ${GATEWAY_PORT:-80}
  static_file: ./imports/traefik/traefik.yml   # projenin traefik.yml'ı (isteğe bağlı)
  dashboard_port: 8089
  compose: {ports: ["8098:8098"], volumes: ["./imports/traefik/dynamic:/etc/traefik/dynamic:ro"]}
services:
  kafka:
    group: core
    image: confluentinc/cp-kafka:${KAFKA_VERSION}
    env_files: [./envs/infra/.env.kafka]       # sırayla okunur, env üstüne yazar
    compose:
      labels: ["traefik.tcp.routers.kafka.rule=HostSNI(`*`)", "traefik.tcp.routers.kafka.entrypoints=kafka"]
  train-service:
    group: train
    profiles: [train, all]   # compose'daki gibi: profillerinden biri açıkken stack'te
    extends: {file: ./ymls/common.yml, service: golge-env}   # her seferinde oradan okunur
    image: ${MIRSAD_REPO}/train-service/${BRANCH}:${MIDAS_SERVICE_VERSION}
    port: 8080
    route: /api/train
    strip_prefix: false      # replace-path middleware'i yapıyor
    router:
      entrypoints: [websecure]
      tls: true
      middlewares: [simple-chain@file]
  api:
    group: common
    image: registry.example.com/api:latest   # ya da build: {repo: ..., ...} / build: {context: ./api}
    port: 8081           # container'daki port
    local_port: 8081     # IDE'den çalışınca dinlediği port; gateway önce onu dener
    route: /api          # gateway öneki (strip_prefix: false ile silinmez)
    switch: true         # makinende koşarken container'ı durur
    env: {DB_HOST: postgis}
    host_env: {DB_HOST: localhost}   # IDE'de çalıştırmak için env'ler
```

- **profiles**: compose'daki anlamıyla. Kenar çubuğundaki profil düğmeleri (ya da
  `rihtim profile on train`) o profildeki servisleri stack'e katar/çıkarır; açılan profil servislerini
  başlatmaz, **Start all** (ya da servisin kendi Start'ı) başlatır. Profili olan bir workspace'te
  en az bir profil hep açıktır: sonuncusu kapatılamaz, hiçbiri açık değilse ilki açılır. Bir
  servisin kendi aç/kapa ayarı profilden önce gelir.
- Workspace açmak hiçbir şeyi başlatmaz; stack çalışmıyorken yapılan değişiklikler (profil, servis
  kapatma, env) yalnızca üretilen dosyalara yazılır.
- **extends**: bağlantı korunur, taban servis (`golge-env`) her `generate`'te dosyasından okunup
  birleştirilir (image, env_file, environment, labels, volumes...). Taban dosyası servisin Files
  sekmesinde ilk sıradadır; düzenlediğinde onu kullanan bütün servisler bir sonraki restart'ta alır.

Değerler compose gibi açılır: `${VAR}`, `${VAR:-varsayılan}`, `$$`. Değişkenler ortam değişkenlerinden,
sonra `.env`'den gelir. Eski `devenv.yaml` workspace'leri de okunur.

## Komutlar

| Komut | Ne yapar |
|---|---|
| `rihtim import ...` / `export ...` / `workspaces [home <klasör>]` | Yukarıda |
| `rihtim up [servis...]` / `down` / `reset [-y]` | Başlat / durdur (veri kalır) / durdur ve volume'ları sil |
| `rihtim status [--json]` | Ne nerede koşuyor |
| `rihtim start\|stop\|restart <servis>` | |
| `rihtim update [servis...] [--ref <ref>]` / `build` | Yeniden derle (imajlıysa çek) |
| `rihtim ref <servis> [<ref> \| --reset]` / `branches <servis>` | Repodan derlenen servisin branch'i |
| `rihtim enable\|disable <servis>` | Servisi workspace'e ekle / çıkar |
| `rihtim profiles` / `profile on\|off <profil>` | Compose profilleri: hangisi açık, içinde ne var / aç, kapat |
| `rihtim trace <url ya da yol>` | İsteği route'u ve middleware'leri boyunca izler: servis hangi yolu alır (`rihtim trace https://localhost/api/train/health`) |
| `rihtim traefik` | Gateway JSON olarak: route'ların router'ları, projenin middleware'leri ve sertifikaları, çalışan Traefik'in router'ları |
| `rihtim logs [-n N] [--no-follow] [servis...]` | `switch`: neyi neden durdurdu, route'lar nereye gidiyor |
| `rihtim env <servis> [--intellij]` | IDE için env'ler |
| `rihtim local\|docker <servis>` | Container'ı kapalı tut (açılış debug'ı) / geri al |
| `rihtim check` / `generate` | Doğrula / compose ve gateway config'ini yaz |

## Örnekler

- `examples/compose-sample`: Traefik'li, `envs/`, `imports/`, `ymls/` yapısında örnek bir compose
  projesi ve import edilmiş `rihtim.yaml`'ı. `rihtim import examples/compose-sample --dry-run`.
- `examples/microservices`: bir repodan build edilen servisler, IDE'ye geçiş (switch), Kafka/Postgres
  ve kapalı başlayan örnek servislerle genel bir `rihtim.yaml`.

## Derleme

GitHub'daki repo adı `wharf`; uygulama, komutlar ve Go modülü `rihtim` adını kullanır.

```bash
git clone https://github.com/chtcngz/wharf.git rihtim
```

Go 1.26. Yerelde Go yoksa Docker'daki `golang:1.26` imajıyla da olur.

```bash
go build -o bin/rihtim ./cmd/rihtim
go build -tags desktop,production -ldflags "-H windowsgui" -o bin/rihtim-desktop.exe ./cmd/rihtim-desktop   # Windows
go build -tags desktop,production,webkit2_41 -o bin/rihtim-desktop ./cmd/rihtim-desktop                       # Linux
CGO_LDFLAGS="-framework UniformTypeIdentifiers" go build -tags desktop,production -o bin/rihtim-desktop ./cmd/rihtim-desktop   # macOS
go test ./internal/...
```

Windows ikonu/manifest'i: `cmd/rihtim-desktop` içinde `go run github.com/tc-hib/go-winres@v0.3.3 make
--in winres/winres.json --out rsrc`. CI (`.github/workflows/build.yml`) her push'ta test eder, `v*`
tag'inde üç platform için zip üretir.
