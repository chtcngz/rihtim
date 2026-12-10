# Rıhtım: ne yapıldı

device-management için yazılmış `devenv`, her docker compose projesini yönetebilen **Rıhtım**'a
dönüştürüldü. Ekran görüntüsündeki yapı (`envs/`, `imports/`, `ymls/`, `.env`, `<<: *infra-env`
anchor'ları, `env_file`, Traefik ve label'ları) bire bir hedeflendi. O proje diskte olmadığı için aynı
yapıda bir örnek kuruldu: `examples/compose-sample`.

## Kısaca

| İstek | Durum |
|---|---|
| Proje verince workspace oluşsun | `rihtim import <klasör\|dosya\|zip>` ve uygulamada **Import a project** sihirbazı |
| Caddy değil Traefik | Varsayılan gateway Traefik v3. Projenin kendi Traefik'i (static config, entry point'ler, dynamic dosyalar, label'lar) korunarak gateway'e dönüşür. Caddy hâlâ seçilebilir |
| Import / export | Zip bundle (sırlar hariç), düz compose projesi, zip'ten geri import |
| Birden çok proje | Workspace listesi (`%APPDATA%\rihtim\workspaces.json`), uygulamada **Workspaces** ekranı, CLI'da `-C <isim>` |
| Asıl projeye dokunmasın | Import projeyi **workspaces klasörüne kopyalar** (varsayılan `Belgeler\Rihtim\<isim>`); uygulamadaki her düzenleme kopyaya gider |
| İsim | Rıhtım: `rihtim.exe`, `rihtim-desktop.exe`, `rihtim.yaml`, `.rihtim/` |

## Import nasıl çalışıyor

1. Klasördeki bütün compose dosyalarını bulur (`docker-compose.yml`, `ymls/*.yml`; iki seviye).
   Her dosya için "al" ve "açık başlasın" seçilir. Varsayılan: ana dosyadakiler açık, `ymls/` altındakiler
   alınır ama kapalı gelir, uygulamadan tek tek açılır.
2. docker compose gibi okur: anchor/merge key, `include`, `extends`, çoklu `-f` birleştirme, `.env`
   değişkenleri (`${KAFKA_VERSION}`).
3. Dönüştürür:
   - `env_file` → `env_files` (uygulamadaki Configuration'da sekme olarak düzenlenir,
     Environment tablosu her değişkenin hangi dosyadan geldiğini gösterir)
   - mount'lar, volume'lar, network'ler, healthcheck, depends_on → aynen
   - `build:` → klasör git reposundaysa repo olarak (branch seçilebilir), değilse düz klasör build'i
   - `profiles` → kapalı servis
   - **traefik servisi → gateway.** `command` argümanları, `TRAEFIK_*` env'leri ya da mount edilen
     `traefik.yml` static config olur; `kafka :8098` gibi entry point'ler, port'lar, dashboard korunur
   - **traefik label'ları:** TCP router'lar (`HostSNI(`*`)`), Host kuralları, TLS aynen çalışır.
     `:80`'de düz `PathPrefix(`/x`)` router'ı **route**'a çevrilir; o servis artık IDE'ye yönlendirilebilir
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

**Eski davranış** hâlâ seçilebilir: sihirbazda "In the project folder itself", CLI'da `--in-place`.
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
| `internal/importer/` | compose okuma, dönüştürme, Traefik → gateway |
| `internal/generate/traefik.go`, `switch.sh` | Traefik config'i ve dinamik rotalar |
| `internal/bundle/`, `internal/workspaces/` | export/import zip, workspace listesi |
| `cmd/rihtim/workspace_cmds.go` | `import`, `export`, `workspaces` komutları |
| `examples/compose-sample/` | ekran görüntüsündeki yapıda örnek proje + import edilmiş `rihtim.yaml` |
| `examples/device-management/` | eski `devenv.yaml` (artık `rihtim.yaml`), `.env`'in bir kopyası ve eski README |

## Bilmen gerekenler

- **Hiçbir şey commit edilmedi.** Değişiklikler `claude/hopeful-lamport-08nl6u` branch'inin çalışma
  kopyasında.
- **Çalışan stack'ler:** `sample-stack` hâlâ koşuyor (8088, 8089, 8098, 19092 port'ları);
  durdurmak için `bin\rihtim.exe -C sample-stack down`. Senin `dm-dev` stack'ine dokunulmadı; o hâlâ
  eski `.dev/generated` dosyalarıyla, Caddy ile koşuyor.
- **device-management artık Traefik ile kalkar.** `rihtim -C dm-dev up` ilk seferde gateway'i
  Traefik'e çevirir. Eski davranış için `rihtim.yaml`'da `gateway: {kind: caddy}`.
  Kök dizindeki `.env` yerinde duruyor; `examples/device-management/.env` ondan kopyalandı
  (sadece `DEVICE_MANAGEMENT_DIR` yolu yeni konuma göre düzeltildi).
  Kökteki eski `.dev/` klasörü (build kaynak kopyaları, ~22 MB; durum dosyası boş) artık kullanılmıyor.
  Yeni yerde ilk `update`'te kaynaklar yeniden kopyalanır; `dm-dev`'i yeni yerden kaldırdıktan sonra silinebilir.
- Gerçek projen (ekran görüntüsündeki) üzerinde denenmedi; onu verdiğinde ilk iş
  `rihtim import <klasör> --dry-run` ile ne çıkacağına bakmak olur. Dönüştürülemeyen şeyler
  (configs/secrets, karmaşık router kuralları) uyarı olarak listelenir ve label olarak bırakılır.
- Henüz yok: Traefik middleware'lerini route'a bağlayan arayüz, compose `configs`/`secrets`,
  Linux/macOS'ta masaüstü testi.
