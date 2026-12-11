# Rıhtım: ne yapıldı

Tek bir projeye özel yazılmış `devenv`, her docker compose projesini yönetebilen **Rıhtım**'a
dönüştürüldü. Ekran görüntüsündeki yapı (`envs/`, `imports/`, `ymls/`, `.env`, `<<: *infra-env`
anchor'ları, `env_file`, Traefik ve label'ları) bire bir hedeflendi. O proje diskte olmadığı için aynı
yapıda bir örnek kuruldu: `examples/compose-sample`.

## Kısaca

| İstek | Durum |
|---|---|
| Proje verince workspace oluşsun | `rihtim import <klasör\|dosya\|zip>` ve uygulamada **New workspace** sihirbazı |
| Caddy değil Traefik | Varsayılan gateway Traefik v3. Projenin kendi Traefik'i (static config, entry point'ler, dynamic dosyalar, label'lar) korunarak gateway'e dönüşür. Caddy hâlâ seçilebilir |
| Import / export | Zip bundle (sırlar hariç), düz compose projesi, zip'ten geri import |
| Birden çok proje | Workspace listesi (`%APPDATA%\rihtim\workspaces.json`), uygulamada **Workspaces** ekranı, CLI'da `-C <isim>` |
| Asıl projeye dokunmasın | Import projeyi **workspaces klasörüne kopyalar** (varsayılan `Belgeler\Rihtim\<isim>`); uygulamadaki her düzenleme kopyaya gider |
| İsim | Rıhtım: `rihtim.exe`, `rihtim-desktop.exe`, `rihtim.yaml`, `.rihtim/` |

## Import nasıl çalışıyor

> Beşinci turda değişti (aşağıda): compose dosyaları artık `rihtim.yaml`'a **çevrilmiyor**,
> docker compose'un kendisi okuyor ve çalıştırıyor.

1. Klasördeki compose dosyalarını bulur (`docker-compose.yml`, `ymls/*.yml`; iki seviye). Varsayılan
   ana dosyadır; onun `include` ettiği ve `extends` ile kullandığı dosyalar onun üzerinden okunur.
   Proje `-f a -f b` ile çalışıyorsa dosyalar seçilir.
2. Projeyi **docker compose'a okutur** (`docker compose config`): anchor, `include`, `extends`,
   `env_file`, `.env`, profiller, göreli yollar tam compose'daki gibi.
3. `rihtim.yaml`'a yalnızca compose dosyalarının adını ve compose'un karşılığı olmayan ayarları yazar
   (kapalı servisler, kopyada build'in repo'su). Route'lar Traefik label'larından, gruplar dosya
   adlarından, env'lerin kaynağı compose'un modelinden okunur.
4. Projeyi **yeni bir workspace klasörüne kopyalar** ve `rihtim.yaml`'ı oraya yazar; asıl projeye
   dokunmaz. Ayrıntısı aşağıda, "Değişiklikler nereye yazılıyor". Workspace listeye eklenir.

## Değişiklikler nereye yazılıyor

Uygulamada yapılan her değişiklik **workspace klasörüne** yazılır:

- Files sekmesinde kaydetme, Replace…, ＋ ile yeni dosya
- YAML sekmesi ve Configuration (`rihtim.yaml`, `.env`, env dosyaları)
- Çalışma durumu (`.rihtim/`: üretilen compose, Traefik config'i, build kopyaları)

**Varsayılan: kopya.** Import projeyi workspaces klasöründe yeni bir klasöre kopyalar
(`Belgeler\Rihtim\<proje adı>`, doluysa `-2`, `-3`…). Kopyalanan: compose dosyaları, `ymls/`,
`envs/`, `imports/`, `.env`, kısaca projenin tamamı. Dışarıda kalanlar: `.git`, `node_modules`,
`.idea`, `.gradle`, `.venv`, projenin kendi `.rihtim/` ve `rihtim.yaml`'ı.

- Mount'lar ve env dosyaları kopyayı gösterir. Asıl proje hiç değişmez; import sırasında da değişmez.
- Build klasörleri ve git repoları kopyalanmaz, oldukları yerden **okunur** (build bir şey yazmaz).
- Proje dışını gösteren bir mount (`../baska/dosya`) Files sekmesinde görünür ama **salt okunurdur**
  ("outside · read-only"). Rıhtım workspace dışında hiçbir dosyayı değiştirmez.
- Aynı proje adıyla ikinci bir workspace oluşturulursa uyarır: iki workspace aynı container ve
  volume'ları paylaşır. Yan yana çalıştırmak için import ederken başka bir ad ver.

**Workspaces klasörü değiştirilebilir:**

- Uygulamada: Workspaces ekranının üstünde **Change…** / **Default** düğmeleri; import sihirbazında
  hedef klasörün altındaki **change** bağlantısı.
- CLI'da: `rihtim workspaces home D:\Rihtim`; varsayılana dönmek için `--default`.
- Ayar `%APPDATA%\rihtim\settings.json`'da durur. `RIHTIM_WORKSPACES` ortam değişkeni ayarı ezer.
- Daha önce oluşturulmuş workspace'ler oldukları yerde kalır.

**OneDrive notu:** Senin Belgeler klasörün OneDrive altında (`C:\Users\…\OneDrive\Belgeler`).
Uygulama bunu "cloud-synced" diye işaretler. Container'lar workspace'teki dosyaları mount ettiği için
iki seçenek var:

- workspaces klasörüne sağ tık → "Her zaman bu cihazda tut";
- ya da OneDrive dışında bir klasör seç (ör. `C:\Rihtim`).

**Eski davranış** hâlâ seçilebilir: sihirbazda "This folder itself", CLI'da `--in-place`.
O zaman `rihtim.yaml` compose dosyasının yanına yazılır ve uygulamadaki her düzenleme **projenin
kendi dosyalarını** değiştirir. `examples/compose-sample` (sample-stack) bu şekilde, yerinde import
edilmişti: onda yapılan düzenlemeler repo'daki örnek dosyalarına gidiyor.

## Traefik tarafı

- Rıhtım, projenin static config'ini kendi ihtiyacıyla birleştirip `.rihtim/generated/traefik/traefik.yml`
  yazar: Docker provider (sadece bu projenin container'ları), rotalar için izlenen bir file provider.
- **switch** container'ı her 2 sn'de servisin makinendeki portuna bakar: IDE'de koşuyorsa route
  `host.docker.internal:<port>`'a, değilse container'a gider. Dosyayı Traefik anında okur, restart yok.
- `switch: true` servislerde IDE'deki kopya açıkken Docker'daki durdurulur, kapanınca geri başlar.

## İkinci tur (geri bildirimden sonra)

| İstek | Ne yapıldı |
|---|---|
| Start all hep açık | Her şey ayaktayken pasif; hiçbir şey çalışmıyorken ■ (durdur) pasif. Bir kez çalışıp 0 ile çıkan servisler (`jasper-init`) "Completed" sayılır, Start all'u açık tutmaz; onlarda buton "Run again" |
| Traefik'i nereden ayarlayacağız | Kenar çubuğunda gateway artık **traefik** adıyla görünüyor. **Traefik** sekmesi: neyin nerede ayarlandığı tablosu, Rıhtım route'ları (IDE'ye mi container'a mı gidiyor), çalışan Traefik'in bütün router'ları ve entry point'leri (API'sinden), **Apply** (gateway'i yeniden kurar). Files sekmesinde `traefik.yml`, dynamic dosyalar; YAML sekmesinde `gateway:` bölümü |
| Servise bağlı import dosyaları servisin içinde | **Files** sekmesi: `env_files` ve bind mount'lar (tek dosya ya da klasörün içi), container'daki yoluyla. Metin dosyaları düzenlenir (yml/json/env kaydetmeden önce doğrulanır), zip gibi ikili dosyalar **Replace…** ile değiştirilir |
| Her servis kendi YAML'ını görsün | **YAML** sekmesi: servisin `rihtim.yaml`'daki bölümü, düzenlenebilir; dosyanın geri kalanı (yorumlar, sıra) olduğu gibi kalır. Yanında docker compose'a giden hâli |

Örneğe senin `jasper-init`'in aynısı eklendi (`imports/jasper/jasper.sh`, `export.zip`,
`js.quartz.base.properties`, `envs/infra/.env.jasper`): import edildi, çalıştı, 0 ile çıktı, Files
sekmesinde dört dosyası görünüyor.

## Üçüncü tur

| İstek | Ne yapıldı |
|---|---|
| Files, IntelliJ'deki proje ağacı gibi | Klasörler açılır/kapanır (▸/▾), tıklanan dosya sağda açılır; mount edilen klasörler ve container'daki yolları satırda, Docker volume'ları altta ayrı. Üst çubukta ＋ (yeni dosya), ↻ (yenile), ⊟ (hepsini kapat) |
| YAML'lar IntelliJ gibi renkli, satır numaralı | IntelliJ New UI koyu temasının renkleri: anahtarlar turuncu, string'ler yeşil, sayılar camgöbeği, `${VAR}` mor, yorumlar gri italik. yaml, properties, env, sh, json, sql, xml, conf renklenir. Okunabilir her dosyada satır numarası, bulunulan satır vurgulu, Enter girintiyi korur, Tab girinti ekler, Ctrl+S kaydeder |
| Yeni dosya eklenebilsin | ＋ ya da klasörün yanındaki ＋: mount edilen bir klasörün içine dosya, servise yeni tek dosyalık mount (container'daki yolu önerilir, `compose.volumes`'a eklenir) ya da yeni env dosyası (`env_files`'a eklenir). `rihtim.yaml`'ın geri kalanı olduğu gibi kalır |

## Dördüncü tur: extends, profiles, websecure ve Traefik ekranı

| İstek | Ne yapıldı |
|---|---|
| `profiles: ["train","all"]` | `rihtim.yaml`'da kalıyor. Kenar çubuğunda **Profiles** satırı: `train`'e basınca o profildeki servisler stack'e girer ve başlar, tekrar basınca durup çıkar. Servis başlığında "Turn on the profile train" düğmesi. CLI: `rihtim profiles`, `rihtim profile on train` |
| `extends: {file: ymls/common.yml, service: golge-env}` | Bağlantı korunuyor, kopyalanmıyor: `golge-env` her seferinde `common.yml`'dan okunup servise katılıyor (env_file, environment, labels, volumes...). `common.yml` servisin Files sekmesinde "extends golge-env" etiketiyle ilk sırada; image'ı olmayan taban servisler (`golge-env`) ayrı servis olarak alınmıyor |
| Router `websecure`, `tls=true`, `simple-chain@file` | Route'un router'ına taşınıyor: `router: {entrypoints: [websecure], tls: true, middlewares: [simple-chain@file]}`. Senin projende `:80` yok, bu yüzden şarttı. Link `https://` olarak gösteriliyor. `strip_prefix: false`: önek silmeyi senin `replace-path`'in yapıyor |
| Traefik ekranı | Aşağıda |

**Traefik sekmesine gelenler** (senin `traefik.yml` / `middleware.yml`'ından):

- **Try a URL**: `https://localhost/api/train/actuator/health` yaz, adım adım görürsün: hangi route,
  `simple-chain` → `replace-path` yolu `/actuator/health` yaptı → `block-swagger` eşleşmedi →
  `redirect-to-https` zaten https. Sonunda servisin aldığı yol, container'daki ve IDE'deki adresiyle.
  `/swagger-ui/...` denersen `block-swagger`'da durduğunu gösterir. Her servis linkinin yanında **trace**.
- **Middlewares** tablosu: her middleware ne yapıyor (düz cümleyle), kim kullanıyor, hangi dosyadan.
  Tanımlı olmayan bir middleware'e başvuru varsa (ör. bir chain'deki `redirect-to-https` hiçbir yerde
  yoksa) üstte uyarı: Traefik o router'ları kapatır.
- **Certificates**: `golge.crt` hangi adlar için geçerli, kim imzalamış, kaç gün kaldı (30 günden azsa
  sarı, geçmişse kırmızı).
- Route tablosunda entry point'ler, TLS ve middleware zinciri.
- `api.insecure: false` olduğu için Traefik API'sine Rıhtım kendi entry point'inden (`127.0.0.1`'e açık)
  ulaşıyor; senin ayarına dokunmuyor. Docker provider'ına da sadece bu projenin container'larını
  görmesi için constraint ekleniyor (seninkinde yoktu).

Örnek proje (`examples/compose-sample`) senin yapına göre genişletildi: `websecure :443` (8443'e açık),
kendinden imzalı `sample.crt`, `replace-path` / `block-swagger` / `redirect-to-https` / `simple-chain` /
`ip-whitelist`, `common.yml`'da `golge-env` tabanı ve onu extend eden, `train`/`all` profilli
`train-service`.

Not: `redirectScheme`'de `port` yoksa Traefik https isteğini de 443'e yönlendirir. Örnek websecure'u
8443'ten açtığı için orada `port: "8443"` verildi; trace bu durumu da gösteriyor.

## Beşinci tur: rihtim.yaml'a çevirmek yerine doğrudan docker compose

Sorun: import compose dosyalarını kendi `rihtim.yaml` biçimine çeviriyordu; her compose özelliği
(`include`'un `project_directory`'si, `.env` ayrıştırma...) ayrıca taklit edilmek zorundaydı ve
çeviriden hatalar çıkıyordu.

Şimdi:

| | |
|---|---|
| Servislerin kaynağı | Projenin compose dosyaları, olduğu gibi. Rıhtım onları `docker compose config --format json` ile okur (kendi YAML ayrıştırıcısı yok) |
| Çalıştırma | `docker compose -p <proje> -f <projenin dosyaları> -f .rihtim/generated/override.yaml up -d` |
| Override | Yalnızca Rıhtım'ın eklemeleri: kapalı servisler `profiles: !override [rihtim-off]`, kapalı servise olan `depends_on`'un düşürülmesi, projenin Traefik'ine Rıhtım'ın static config'i ve portları, switch container'ı, `host.docker.internal`, uygulamada değiştirilen env'ler, varyantın image'ları, branch'ten build. Compose ≥ 2.24.4 |
| `rihtim.yaml` | Birkaç satır: `project`, `compose.files`, gerekirse servis başına `route`, `local_port`, `switch`, `enabled: false`, `group`, `build: {repo, ref}` |
| YAML sekmesi | İki bölüm: servisin compose dosyasındaki tanımı (düzenlenir, kaydetmeden önce docker compose'a okutulur) ve `rihtim.yaml`'daki bölümü; yanında docker compose'a giden birleşmiş hâli |
| Files sekmesi | Servisin compose dosyası en üstte; ＋ ile eklenen mount/env dosyası compose dosyasına yazılır |
| Gateway | Projenin `traefik` servisi kendi adıyla, kendi grubunda; projede Traefik yoksa Rıhtım'ın kendi gateway'i |
| Eski workspace'ler | Aynen çalışır. `rihtim migrate` ya da uygulamadaki **Older workspace…** notu yerinde yeniden import eder: proje adı, kapalı servisler, build repo/branch'leri korunur; eski dosya `rihtim.yaml.bak` |
| Export compose | Projenin dosyaları + override'ın birleşimi (`docker compose config`), yollar göreli |

Denenenler (bu tur, Docker 29 / compose 5.7 ile):

| Ne | Sonuç |
|---|---|
| `go test ./internal/...`, `go vet` | geçti |
| `examples/compose-sample` import (kopya) + `up`, kafka/postgis kapalı | `/api/hello` → api (prefix silinmiş), `/` → web, `Host: train.localhost` → train (projenin label'ı), dashboard 200; api'nin postgis bağımlılığı düşürüldü |
| `train` profili + `up` | `https://localhost:8443/api/train/x` → train-service, `simple-chain` (replace-path) uygulanmış |
| Switch: makinede :8081 | `/api` makineye geçti, süreç kapanınca container'a döndü |
| Servis kapat/aç | container silindi, açınca geri geldi |
| Branch'ten build (`rihtim ref app feature`, `update`) | feature branch'i derlendi; `--reset` ile çalışma kopyasına döndü |
| Varyant (başka proje adı, başka redis image'ı) | override'da image, `sample-v2-redis-1` redis:7.4 ile koştu |
| `export compose` | `docker compose config -q` geçerli, mutlak yol yok |
| Eski biçimde workspace → `rihtim migrate` | yeni `rihtim.yaml`, `.bak`, birleşmiş config geçerli |
| Masaüstü arayüzü | gerçek Go verisiyle tarayıcıda: YAML sekmesi (iki bölüm + birleşmiş), gateway, Files, Configuration, import sihirbazı (dosya ve servis seçimi), migrate notu; JS hatası yok |

## Altıncı tur: ilk başlatmada temiz kurulum

Yeni bir workspace'in ilk başlatılışında compose projesinin Docker'da önceden kalmış volume'ları
silinir (örneğin projenin `docker compose` ile çalıştırılmasından kalan `sample-stack_pgdata`):
veritabanı boş açılır, init script'leri çalışır. Bir kez olur; sonraki başlatmalarda veri kalır.
Import ekranı silinecek volume'ları önceden gösterir, **keep them** (CLI'da `--keep-volumes`) onları
bırakır. `migrate` bir workspace'in verisine dokunmaz. Denendi: projede `docker compose` ile redis'e
yazılan veri workspace'in ilk başlatılışında gitti, workspace'te yazılan veri ikinci başlatmada kaldı;
`--keep-volumes` ile eski veri kaldı.

## Export

- **Export bundle** (`rihtim export zip x.zip`): workspace + kullandığı dosyalar. `.env` girmez; yerine
  sır gibi görünen değerleri boşaltılmış `.env.example` girer. Diğer makinede Import → zip.
- **Export compose** (`rihtim export compose <klasör>`): Rıhtım'sız çalışan düz proje,
  `docker compose -f rihtim-compose.yaml up -d`.

## Denenenler

| Ne | Sonuç |
|---|---|
| `go test ./internal/...` (yeni: importer, bundle, env_files testleri) | geçti |
| `examples/compose-sample` import + `up` | Traefik :8088'de; `/api/hello` → api (prefix silinmiş), `/` → web; dashboard :8089 |
| IDE senaryosu: makinede :8081'de süreç açıldı | `/api` makineye geçti; süreç kapanınca container'a döndü |
| Zip export → başka klasöre import | açıldı, listeye eklendi, `.env` bundle'da yok |
| Compose export | `docker compose config` geçerli |
| Masaüstü uygulaması | derlendi ve açıldı; Workspaces, Import sihirbazı, env dosyası sekmeleri tarayıcıda örnek veriyle kontrol edildi |
| `train` profili açıldı (`rihtim profile on train`) | `train-service` başladı; `https://localhost:8443/api/train/hello` → servis `/hello` aldı (replace-path), `golge-env`'den gelen env'lerle |
| `/api/train/swagger-ui/index.html` | 301 (block-swagger); `rihtim trace` aynısını gösterdi |
| Traefik API (`api.insecure` olmadan) | `rihtim-api` entry point'inden okundu: Traefik 3.6, bütün router ve middleware'ler |
| Traefik sekmesi, profiller, extends dosyası | tarayıcıda gerçek verilerle kontrol edildi |

## Nerede ne var

| | |
|---|---|
| `bin/rihtim-desktop.exe`, `bin/rihtim.exe` | Windows derlemeleri |
| `internal/importer/` | compose dosyalarını bulma, `rihtim.yaml`'ı yazma, eski workspace'i taşıma (migrate) |
| `internal/config/compose.go`, `gateway.go` | projeyi docker compose'a okutma, servisler, route'lar, gateway |
| `internal/generate/override.go` | Rıhtım'ın compose override'ı |
| `internal/generate/traefik.go`, `switch.sh` | Traefik config'i ve dinamik rotalar |
| `internal/bundle/`, `internal/workspaces/` | export/import zip, workspace listesi |
| `cmd/rihtim/workspace_cmds.go` | `import`, `export`, `workspaces` komutları |
| `examples/compose-sample/` | ekran görüntüsündeki yapıda örnek proje (`include`, `extends`) + yerinde import edilmiş `rihtim.yaml` |
| `examples/microservices/` | kaynaktan build edilen servisler, switch ve örnek servislerle genel bir `rihtim.yaml` |

## Bilmen gerekenler

- Gerçek projen (ekran görüntüsündeki) üzerinde denenmedi. Proje `docker compose up -d` ile açılıyorsa
  Rıhtım'da da aynı şekilde açılır; açılmıyorsa hata docker compose'un kendi mesajıdır
  (`rihtim import <klasör> --dry-run` ile önce bakılabilir).
- Henüz yok: Traefik middleware'lerini route'a bağlayan arayüz, Linux/macOS'ta masaüstü testi.

## Yedinci tur: başlatma sırası, dolu portlar, OneDrive kopyası

Sorun: yeni bir workspace ilk başlatıldığında healthcheck'i bekleyen servisler (`depends_on: condition:
service_healthy`) düşüyordu; aynı klasörde `docker compose up -d` ise hepsini sırayla kaldırıyordu.
Fark Rıhtım'ın eklediği iki şeydi, bir de kopyalama:

| Sebep | Ne yapıldı |
|---|---|
| Gateway'in portu (80) makinede bir programda (IIS, HTTP.sys...): compose gateway'de durup healthcheck bekleyenleri "interrupted by the failure of gateway" diye bırakıyordu | `up` önce portlara bakar: başka bir container ya da **makinedeki bir program** tutuyorsa o servis ve ona bağlı olanlar dışarıda kalır, diğerleri compose'un sırasıyla başlar; hata neyin tuttuğunu ve `gateway.port`'u söyler. Masaüstündeki "Ports in use" penceresi programları da gösterir; "Start anyway" artık "Start the others" |
| Yeni workspace'te gateway portu dolu | Import boş bir port seçer (8080…), `rihtim.yaml`'a `gateway.port` yazar, uyarır |
| Switch 90 sn sonra bağımlılığa bakmadan `docker start` ediyordu: uzun süren bir veritabanı init'inde servis db hazır olmadan kalkıyordu | Switch container'ın `com.docker.compose.depends_on` label'ına bakar: healthy / running / 0 ile bitmiş olmadan başlatmaz, neyi beklediğini log'a yazar |
| Kopyalama düzenli dosya olmayan her şeyi sessizce atlıyordu: Windows'ta **OneDrive dosyaları** (Go 1.23'ten beri "irregular"), link'ler, junction'lar | Kopya bunları dosya/klasör olarak alır (döngüye girmeden); okunamayan link'ler import planında uyarı olarak çıkar. Export zip de aynı |

Denenenler (Docker 29 / compose 5.7): 80 bir container'da → gateway atlandı, db healthy olunca app ve
worker başladı, switch "db (service_healthy)" diye bekledi; 8080 bir Python sunucusunda → "held by a
program on this computer"; import 80 doluyken 8080'i seçti; link'li dosya/klasör kopyalandı (eski kod
kopyalamıyordu). `go test ./internal/...` geçti, Windows için derlendi.

## Sekizinci tur: Switch sekmesi

Servis sayfasında **Switch** sekmesi: servisin makinende nasıl çalışacağı, `rihtim.yaml`'daki bölümü
form olarak.

| Alan | rihtim.yaml | Ne yapar |
|---|---|---|
| Port on your machine | `local_port` | IDE'de çalışan sürecin portu; boşsa container portu (kullanılamıyorsa nedeni yazar). Yayınlanan ya da başka servisin portu seçilemez |
| Stop its container while it runs on my machine | `switch: true` | Süreç açılınca container durur, kapanınca 20 sn sonra geri başlar |
| Environment on your machine | `host_env` | Container'daki her değişken yanında; boş bırakılan container'ın değeri. Başka servisi `ad:port` diye gösterenler için `localhost:<yayınlanan port>` önerisi, tek tuşla hepsi. "Copy for IntelliJ" bütün ortamı verir (container'ınki + `host_env`) |

- **İki yönlü:** kaydedince yalnızca `services.<servis>` bölümüne yazılır, dosyanın geri kalanı ve
  yorumlar kalır. `rihtim.yaml` başka yerden (YAML sekmesi, Configuration, editör) değişince uygulama
  2 sn içinde görür: Switch, Environment, YAML sekmeleri ve Configuration yenilenir; kaydedilmemiş
  değişiklik varsa üzerine yazılmaz, "değişti, yükle" notu çıkar ve eski dosyanın üstüne kaydetme
  reddedilir.
- **Çalışan stack hemen alır:** switch ayarları (switch, local_port, route) nereden değişirse değişsin
  switch container'ı ve gateway güncellenir; switch'i kapatılan servisin switch'in durdurduğu
  container'ı yeniden başlar.
- `rihtim env <servis>` de artık bütün ortamı verir (container'ınki + `host_env`).

Denenenler: form tarayıcıda gerçek Go koduyla (kaydet, dışarıdan değiştir, çakışma, port uyarıları);
çalışan stack'te switch açma/kapama (switch container'ı yeni ayarı aldı, durdurulan container geri
geldi); `go test ./internal/...`.

## Dokuzuncu tur: lokaldeki servisin yayınlanmamış servislere erişimi

Sorun: IDE'de çalışan servis `configuration-service:8888` gibi container adlarıyla çağırıyordu; makine
bu adları çözemez, stack de o portları dışarı açmıyordu.

- Lokalde çalışabilen her servisin (local_port, switch ya da host_env'i olan) ortamında geçen diğer
  servisler bulunur: `ad:port`, port yazmayan URL'ler (`jdbc:postgresql://db/app` → şemanın portu),
  `X_HOST=ad` + `X_PORT=...` çiftleri. Container adı ve network alias'ları da sayılır; `redis:7.2`
  gibi imaj etiketleri sayılmaz.
- Stack'in yayınlamadığı her biri override'da `127.0.0.1:<20000+port>:<port>` olarak açılır
  (8888 → 28888): makinede çalışan bir veritabanının portuyla çakışmasın diye container'ınkiyle aynı
  değil. Yalnızca `X_HOST=ad` (port değişkeni yok) ise aynı port, boşsa.
- `services.<ad>.host_port: N` portu elle verir, `host_port: 0` hiç açmaz.
- Switch sekmesinde "Services it calls" tablosu: her servis, makineden hangi adresle ulaşıldığı.
  Ortam önerileri buna göre: `http://localhost:28888/config`, `REDIS_HOST=localhost`, `REDIS_PORT=26379`.
- Bu açılan portlar değişince çalışan stack'te yalnızca o servisin container'ı yeniden oluşturulur.

Denenenler: gerçek stack'te `configuration-service` host'tan `localhost:28888` ile cevap verdi;
`host_port: 18888` yazılınca container yeni portla yeniden oluştu; birim testleri.

Düzeltme (aynı tur): "Copy for IntelliJ" / "Copy as .env" ve `rihtim env` hâlâ container adlarını
veriyordu; artık host_env'de olmayan her değişken için localhost'lu değeri verir. Açma işi yalnızca
lokalde çalışan servislerle sınırlı değil: her servisin ortamında geçen servis:port açılır
(compose'un bilmediği bir port da olsa, ör. `configuration-service:8080`). `host_port: N` verilen
serviste env'de geçen diğer portlar yine otomatik açılır.
