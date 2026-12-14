# ⚓ Rıhtım

Docker compose projelerin için workspace yöneticisi. Bir compose projesini verirsin, Rıhtım ondan bir
**workspace** çıkarır: bütün servisler Docker'da, tek bir gateway'in (Traefik) arkasında koşar;
üzerinde çalıştığın servisi IDE'den başlattığında istekler kendiliğinden ona gider, Docker'daki kopyası
durur. Workspace'i zip olarak başka makineye taşırsın ya da Rıhtım'sız çalışan düz bir compose
projesine çevirirsin.

İki araç, aynı işi yapar:

- **rihtim-desktop**: masaüstü uygulaması. Workspace listesi, import sihirbazı, servisler, loglar,
  env'ler ve env dosyaları, build'ler, export; kapatınca tray'de çalışmaya devam eder.
- **rihtim**: aynısının komut satırı.

```bash
rihtim import ~/projects/golge-stack     # compose projesinden workspace (proje docker compose ile okunur)
rihtim -C golge-stack up                 # her şey Docker'da, Traefik'in arkasında
rihtim -C golge-stack export zip golge.zip   # başka makineye
rihtim import golge.zip                  # ...orada
```

## Import: compose projesinden workspace

`rihtim import <klasör | compose dosyası | bundle.zip>` ya da uygulamada
**Workspaces → ＋ New workspace…**.

Proje **çevrilmez**: compose dosyaları tek doğru kaynaktır. Rıhtım projeyi `docker compose config`
ile docker compose'un kendisine okutur, çalıştırırken de
`docker compose -f <projenin dosyaları> -f .rihtim/generated/override.yaml up -d` der. `rihtim.yaml`
yalnızca compose dosyalarını adlandırır ve compose'un karşılığı olmayan birkaç ayarı tutar. Yani
`include`, `extends`, anchor'lar, `env_file`, `.env`, profiller, göreli yollar tam docker compose'daki
gibi çalışır; Rıhtım'da açılan proje `docker compose up -d` ile açılanın aynısıdır.

- **Compose dosyaları:** varsayılan ana dosya (`compose.yaml`, `docker-compose.yml`...); onun
  `include` ettiği ya da `extends` ile kullandığı dosyalar onun üzerinden okunur. Proje
  `docker compose -f a.yml -f b.yml` ile çalışıyorsa `-f` ile (uygulamada tablodan) seçilir.
- **Servisler:** hepsi açık gelir; `--off <servis>` (uygulamada servis tablosundaki kutu) bir servisi
  sonradan açılmak üzere stack dışında bırakır. `profiles` olan servisler profili açıkken stack'tedir.
- **Rıhtım'ın override'ı** (`.rihtim/generated/override.yaml`) yalnızca eklemeleri tutar: kapalı
  servisler (`profiles: [rihtim-off]`), kapalı servise olan `depends_on`'ların düşürülmesi, gateway'in
  static config'i ve port'ları, switch container'ı, `host.docker.internal`, uygulamada değiştirilen
  env'ler, başka bir image sürümü, branch'ten build. Compose ≥ 2.27 gerekir (`!override`/`!reset`;
  2.24–2.26 include edilen servislerde ve extends'te env_file yollarını yanlış okur).
- `build:` → context bir git reposundaysa çalışma kopyası derlenir, uygulamadan (ya da
  `rihtim ref`) branch seçilebilir; değilse klasörden düz build.
- **Traefik:** projenin `traefik` servisi (ya da image'ı `traefik` olan ilk servis) gateway olur:
  kendi entry point'leri, mount'ları, dynamic dosyaları ve label'larıyla çalışır, Rıhtım static
  config'ini ve route'larını ekler. Projede Traefik yoksa Rıhtım kendi gateway'ini ekler.
  `:80`/`:443` entry point'inde düz bir `PathPrefix(`/x`)` router'ı **route** olur: o servis IDE'ye
  yönlendirilebilir.

Nereye yazılır:

- **Yeni workspace** (varsayılan): proje, workspaces klasöründe yeni bir klasöre kopyalanır
  (`Belgeler\Rihtim\<ad>`; doluysa `<ad>-2`; `--to <klasör>` ile başka yer). Kopyalanan: projenin
  tamamı; `.git`, `node_modules`, `.idea`, `.gradle`, `.venv`, eski `.rihtim/` ve `rihtim.yaml` hariç.
  Uygulamadaki her düzenleme kopyaya gider, **asıl projeye dokunulmaz**. Kopyada `.git` olmadığı için
  build context'i bir git reposunda olan servisler o repodan derlenir (`build.repo`).
- **Yerinde** (`--in-place`, uygulamada "This folder itself"): `rihtim.yaml` compose
  dosyasının yanına. Bundan sonra uygulamadaki düzenlemeler projenin kendi dosyalarını değiştirir.

`--dry-run` yazılacak `rihtim.yaml`'ı gösterir, `--json` planı JSON olarak verir.

**İlk başlatma temiz kurulumdur.** Yeni bir workspace'in (import, bundle, başka bir workspace'ten
türetilen) ilk başlatılışında, compose projesinin Docker'da önceden kalmış volume'ları
(`<proje>_pgdata` gibi: projenin daha önce `docker compose` ile çalıştırılmasından ya da aynı adlı
başka bir workspace'ten) container'larıyla birlikte silinir; veritabanı boş açılır, init script'leri
çalışır. Bu bir kez olur: sonraki başlatmalarda veri kalır. Import ekranı ve `rihtim import` hangi
volume'ların silineceğini önceden gösterir; **keep them** / `--keep-volumes` onları olduğu gibi bırakır.
Yerinde yeniden import (`migrate`) bir workspace'in verisine dokunmaz. Sonradan sıfırlamak için
**Delete data…** / `rihtim reset`.

### Eski workspace'ler: `rihtim migrate`

Önceki sürümlerin import'u compose dosyalarını `rihtim.yaml`'a çeviriyordu (servisler `rihtim.yaml`'da
tanımlı). Böyle bir workspace aynen çalışmaya devam eder; compose dosyalarına geçmek için
`rihtim -C <workspace> migrate [-f <dosya>]... [--dry-run]` ya da uygulamada kenar çubuğundaki
**Older workspace: let docker compose read the project →**. Workspace yerinde yeniden import edilir:
proje adı, kapalı servisler ve build'lerin repo/branch'i korunur, eski dosya `rihtim.yaml.bak` olarak
kalır. Yalnızca eski `rihtim.yaml`'da olan ayarlar (oraya elle eklenmiş env, volume...) taşınmaz:
gerekiyorsa compose dosyalarına yazılır.

## Uygulamada bir servis

Servise tıklayınca sekmeler:

| Sekme | Ne var |
|---|---|
| Logs, Environment, Build/Image | Canlı log (filtre, seviye filtresi, satır zamanı; yukarı kaydırınca eski satırlar gelir), env'ler (hangisi hangi dosyadan), derleme |
| **Files** | IntelliJ'deki proje ağacı gibi: servisin okuduğu workspace dosyaları, yani tanımlandığı compose dosyası, `extends` tabanı, `env_file`'lar ve bind mount'lar (`./imports/jasper/jasper.sh → /jasper.sh`, mount edilen klasörlerin içi). Klasörler açılıp kapanır, tıklanan dosya açılır. Metin dosyaları (yml, properties, sh, conf, sql, env...) renkli ve satır numaralı bir editörde düzenlenir (Ctrl+S); dosya yerinde yazılır, container hemen görür. Zip gibi ikili dosyalar **Replace…** ile değiştirilir. **＋** yeni dosya ekler: mount edilen bir klasöre, yeni bir mount olarak ya da yeni env dosyası olarak (servisin compose dosyasına eklenir). Compose dosyası kaydedilmeden önce docker compose'a okutulur. Workspace dışındaki dosyalar salt okunurdur |
| **YAML** | Servisin compose dosyasındaki bölümü ve `rihtim.yaml`'daki bölümü, ayrı ayrı düzenlenebilir (dosyaların geri kalanına dokunulmaz; kaydetmeden önce proje docker compose'a okutulur). Yanında docker compose'a giden hâli: override'la birleşmiş, salt okunur |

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
  sil, açık port'lar tıklanabilir bağlantı, loglar ve `inspect`. Proje satırı projenin bütün
  container'larını birlikte başlatır, durdurur, yeniden başlatır (`compose restart` gibi, durmuş
  olanları da) ya da onaydan sonra siler: `compose down` gibi, compose dosyası olmadan da; container'lar
  önce durdurulur, anonim volume'larıyla silinir, sonra projenin ağları silinir. İsimli volume'lar ve
  image'lar kalır, `docker compose up` projeyi yeniden kurar. Silme denetim kaydına geçer.
- **Loglar:** container'ın ≡ düğmesi canlı logunu açar; proje satırındaki ≡ projenin bütün
  container'larının logunu tek akışta, zaman sırasıyla birleştirir (her satırın başında renkli servis
  adı). Servis ekranındaki log gibi: Ctrl+F filtresi (eşleşen yer işaretlenir), seviye filtresi
  (hepsi, info ve üstü, uyarı ve hatalar, yalnız hatalar; stack trace satırları başlarındaki satırın
  seviyesini alır), Docker'ın satır zamanı, takip, satır kaydırma, kopyala, kaydet. Proje logunda
  servis çipleri o servisin satırlarını gizler/gösterir, çift tık yalnız onu gösterir. Bir container
  durup yeniden başlayınca ya da `compose up` onu yeniden yaratınca log kesilmez: "durdu" ve
  "başladı" notu düşer, kalan yerden devam eder. Açılışta son 1000, 5000 ya da 20000 satır okunur.
- **Dosyalar:** container'ın 📁 düğmesi içindeki dosyaları açar: solda klasör (ad, boyut, değişme
  zamanı, izinler; ada, boyuta ya da zamana göre sıralanır, filtrelenir), üstte yol çubuğu (parçalarına
  tıklanır, Ctrl+L ile yol yazılır, Alt+↑ bir üst klasör). Bir dosya sağda açılır: metinse renkli
  düzenleyicide düzenlenir, Ctrl+S ile kaydedilir (dosyanın sahibi ve izinleri korunur); ikili ya da
  2 MB'tan büyükse indirilir. Linkler izlenir, klasöre giden link klasör gibi açılır. Yeni dosya ya da
  klasör, bilgisayardan dosya yükleme, dosya ya da klasör indirme (klasör `.tar` olarak) ve silme de
  buradan yapılır; yazma, yükleme ve silme denetim kaydına geçer. Dosyanın nerede durduğu da yazar:
  container'ın kendi katmanında (container yeniden yaratılınca gider), bir volume'da, bilgisayardan
  bağlanmış bir klasörde ya da tmpfs'te. Durmuş container'ın, kabuğu olmayan imajların dosyaları da
  Engine'in arşiv API'siyle okunur ve yazılır; yalnız silmek için kabuğu olan, çalışan bir container
  gerekir.
- **Yerel alan adları:** HTTP sunan her çalışan container'a `.localhost` altında bir ad verilir:
  compose servisine `servis.proje.localhost` (ör. `http://api.shop.localhost:7080/`), her container'a
  kendi adıyla `container.localhost`. Tarayıcılar `.localhost` altındaki her adı kendiliğinden bu
  bilgisayara gönderir; `hosts` dosyasına bir şey yazılmaz. İsteği Rıhtım'ın içindeki küçük bir proxy
  (yalnız `127.0.0.1`'de, varsayılan port 7080) container'ın yayınladığı porta iletir; Host başlığı
  ve WebSocket olduğu gibi geçer. Engine bu bilgisayarın Linux çekirdeğinde çalışıyorsa (Docker
  Desktop'ın VM'i değil, rootless değil) yayınlanmamış port da container'ın kendi adresinden
  ulaşılır. Port birden çoksa web'e benzeyeni seçilir (80, 8080, 3000…; veritabanı portları hiç),
  `rihtim.domain.port=8080` etiketi seçer; `rihtim.domain=shop` etiketi `shop.localhost` adını da
  ekler. Adlar container satırında ve Overview'un Quick Links'inde tıklanır; `http://localhost:7080/`
  hepsini listeler. **Settings**'te kapatılır ya da portu değiştirilir (80 en kısa bağlantıyı verir,
  workspace gateway'i 80'i kullanmıyorsa).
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

## Eklentiler (Extensions)

Kenar çubuğundaki **Extensions** sayfası, her workspace'in ortak kullandığı servisleri kurar. İlki **AKHQ**
(Kafka arayüzü). **Install** yeter: compose dosyası Rıhtım'ın içinden gelir
(`internal/plugins/catalog/akhq/`), eklenti hiçbir workspace'e ait olmayan `rihtim-common` projesinde,
`http://localhost:8085`'te (yalnızca 127.0.0.1) çalışır. Dosyaları `%APPDATA%\rihtim\common\` altında.

- **Kafka kendiliğinden bulunur.** Açık workspace'in compose projesinde image'ı Kafka olan (apache, confluent,
  bitnami, redpanda) ya da `KAFKA_ADVERTISED_LISTENERS`'ı olan servis aranır. Container'lar için olan listener
  alınır (`INTERNAL://kafka:29092`), makineye verilen `localhost:19092` değil: container'dan `localhost`
  kendisidir. AKHQ o servisin Docker network'üne katılır.
- **Bulunamazsa AKHQ başlamaz**, kartta adres formu çıkar. Girilen değer **yalnızca o workspace'e** aittir.
- **Workspace değişince** AKHQ eski network'ten çıkar, yenisine katılır, ayarı yeniden yazılır ve restart olur
  (Activity'de görünür). Değişen bir şey yoksa restart olmaz.
- **Elle eklenen broker'lar** (Settings → Brokers added by hand) workspace değişiminden etkilenmez.
  `localhost:9092` yazılırsa AKHQ'ya `host.docker.internal:9092` olarak verilir.
- Workspace durdurulurken (Stop, Reset, Restart) AKHQ önce network'ten çıkarılır, yoksa Docker network'ü
  silemezdi; workspace kalkınca geri katılır.

İkincisi **RedisInsight** (Redis arayüzü, `http://localhost:5540`), AKHQ ile aynı şekilde çalışır:

- **Redis kendiliğinden bulunur.** Açık workspace'te image'ı `redis`, `redis-stack`, `valkey`, `keydb` ya da
  `dragonfly` olan her servis bir veritabanıdır; servis adı ve container portuyla bağlanılır (`redis:6379`).
  Port `--port`'tan, şifre `--requirepass`'ten ya da `REDIS_PASSWORD`'den okunur.
- **Open** doğrudan workspace'in veritabanının anahtar listesini açar; lisans ekranı ve "veritabanı ekle"
  adımı yoktur (`RI_ACCEPT_TERMS_AND_CONDITIONS`).
- Rıhtım bağlantıları `generated/databases.json`'a yazar (`RI_PRE_SETUP_DATABASES_PATH`); RedisInsight her
  açılışta bunu okur, listede olmayanları siler. **Workspace değişince** eski workspace'in veritabanı
  gider, yenisininki gelir. Elle eklenen sunucular (Settings) ve RedisInsight'ın kendi penceresinde
  eklenenler kalır.
- Bulunamazsa başlamaz; adres, kullanıcı, şifre, veritabanı numarası ve TLS kartta girilir, yalnızca o
  workspace'e aittir.

## Tray

Windows'ta (ve durum alanı olan Linux masaüstlerinde: KDE, Xfce, Cinnamon, AppIndicator eklentili
GNOME) Rıhtım'ın bildirim alanında bir ikonu var. İkonun noktası durumu söyler: mavi hiçbir şey
çalışmıyor, yeşil workspace çalışıyor, amber bir container kendiliğinden durdu, kırmızı Docker cevap
vermiyor. Üstüne gelince aynısı yazıyla görünür.

- **Pencereyi kapatmak uygulamayı kapatmaz**, tray'e gizler: watcher (ölen container bildirimi,
  Docker yeniden başlayınca stack'i geri kaldırma), auto-prune, zamanlanmış yedekler ve crash
  webhook'ları çalışmaya devam eder. İkona tıklamak (ya da Rıhtım'ı yeniden başlatmak) pencereyi geri
  getirir. İlk gizlemede bunu söyleyen bir bildirim çıkar.
- **Menü:** Open Rıhtım; açık workspace'in durumu (`shop: 5 of 7 up, 1 stopped on its own`);
  **Start all** / **Stop all**; Docker'ın durumu (aktif context yerel değilse adıyla); **Keep running
  when the window closes**; **Quit Rıhtım**. Start all, portları başka container'lar tutuyorsa
  pencereyi açıp uygulamadaki gibi sorar.
- Gizlemeyi kapatmak için menüdeki kutu ya da **Configuration**'daki **Keep in tray**; kapalıyken
  pencereyi kapatmak eskisi gibi çıkar. SIGTERM / Ctrl+C her zaman çıkar.
- Pencere gizliyken servislerin CPU/bellek ölçümü (`docker stats`) durur, pencere gelince sürer.
- macOS'ta tray yok (kullanılan kütüphane Wails'in uygulama delegate'ini ezer); pencereyi kapatmak
  çıkar. Durum alanı olmayan bir Linux masaüstünde de öyle.

## Görünüm

Kenar çubuğunun altındaki **◐** düğmesi temayı ve yazı boyutunu seçer; seçim bu bilgisayarda kalır.

- **Tema:** koyu (varsayılan), açık ya da **System** (bilgisayarınki; o değişince Rıhtım da değişir).
  Her ekran, kod düzenleyicinin renkleri (açıkta IntelliJ Light'ınkiler), loglar ve terminal birlikte
  değişir; açık terminaller de yeni renkleri hemen alır. Windows'ta pencerenin başlık çubuğu da temayı
  izler ve pencere seçilen temayla açılır (öbürünün bir anlık görüntüsü olmadan).
- **Yazı boyutu:** 12'den 16 px'e (varsayılan 13); her ekrandaki yazı ve kod düzenleyicinin satırları
  birlikte büyür. **Ctrl +**, **Ctrl −** ve **Ctrl 0** her yerde çalışır; terminalin içinde ise
  terminalin kendi yazı boyutunu değiştirir.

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

Bir compose projesinin workspace'inde `rihtim.yaml` kısadır; servisler compose dosyalarındadır:

```yaml
project: golge-stack
compose:
  files: [docker-compose.yml]       # docker compose -f ...; boşsa ana dosya
  env_files: []                     # docker compose --env-file ...; boşsa .env
gateway:
  service: traefik                  # gateway olan servis (varsayılan: bulunur); none: Rıhtım'ın kendi gateway'i
  port: 80                          # varsayılan: traefik servisinin :80'e yayınlanan portu
  dashboard_port: 8089
services:                           # yalnızca compose'un karşılığı olmayanlar
  api:
    local_port: 8081     # IDE'den çalışınca dinlediği port; gateway önce onu dener
    switch: true         # makinende koşarken container'ı durur
    host_env: {DB_HOST: localhost}   # IDE'de çalıştırmak için env'ler
  train-service:
    route: /api/train    # varsayılan: servisin Traefik PathPrefix router'ı; none: route yok
    strip_prefix: false
    router: {entrypoints: [websecure], tls: true, middlewares: [simple-chain@file]}
  backoffice:
    enabled: false       # stack dışında, uygulamadan açılır
    group: tools
    build: {repo: ../backoffice, context: app, ref: develop}   # branch'ten build
```

- **profiles**: compose'daki anlamıyla, compose dosyasında yazılır. Kenar çubuğundaki profil düğmeleri
  (ya da `rihtim profile on train`) o profildeki servisleri stack'e katar/çıkarır; açılan profil
  servislerini başlatmaz, **Start all** (ya da servisin kendi Start'ı) başlatır. Profili olan bir
  workspace'te en az bir profil hep açıktır: sonuncusu kapatılamaz, hiçbiri açık değilse ilki açılır.
  Bir servisin kendi aç/kapa ayarı profilden önce gelir. `COMPOSE_PROFILES` dikkate alınmaz: hangi
  servisin koşacağına uygulama karar verir.
- Workspace açmak hiçbir şeyi başlatmaz; stack çalışmıyorken yapılan değişiklikler (profil, servis
  kapatma, env) yalnızca üretilen override'a yazılır.
- Gruplar compose dosyasından gelir: ana dosyanın servisleri `core`, `ymls/train.yml`'dakiler `train`.

Değerler compose gibi açılır: `${VAR}`, `${VAR:-varsayılan}`, `$$`. Değişkenler ortam değişkenlerinden,
sonra `.env`'den gelir.

Servisleri kendisi tanımlayan `rihtim.yaml` (compose dosyası olmayan elle yazılmış workspace'ler,
`examples/microservices` gibi, ve eski import'lar) de okunur; o biçimde `services` altında `image`,
`build`, `env_files`, `env`, `compose: {...}` yazılır. Eski `devenv.yaml` workspace'leri de okunur.

## Komutlar

| Komut | Ne yapar |
|---|---|
| `rihtim import ...` / `export ...` / `workspaces [home <klasör>]` | Yukarıda |
| `rihtim migrate [-f <dosya>]... [--dry-run]` | Eski workspace: servisler `rihtim.yaml` yerine compose dosyalarından okunur |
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
| `rihtim check` / `generate` | Doğrula / override'ı ve gateway config'ini yaz |
| `rihtim yaml <servis> [--compose]` / `files <servis>` | Servisin compose ve `rihtim.yaml` bölümleri (`--compose`: docker compose'a giden hâli) / okuduğu dosyalar |

## Örnekler

- `examples/compose-sample`: Traefik'li, `envs/`, `imports/`, `ymls/` (`include` ve `extends` ile)
  yapısında örnek bir compose projesi ve yerinde import edilmiş `rihtim.yaml`'ı.
  `rihtim import examples/compose-sample --dry-run`.
- `examples/microservices`: bir repodan build edilen servisler, IDE'ye geçiş (switch), Kafka/Postgres
  ve kapalı başlayan örnek servislerle genel bir `rihtim.yaml`.

## Derleme

```bash
git clone https://github.com/chtcngz/rihtim.git
go install github.com/chtcngz/rihtim/cmd/rihtim@latest   # ya da yalnızca CLI'ı kurmak için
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
