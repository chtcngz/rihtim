# Rıhtım çalışma alanı araçları

## Uygulama planı

Go ve mevcut Wails arayüzü kullanılacak. Kalıcı ajan, ek veritabanı veya izleme sunucusu kurulmayacak. Araçlar kullanıcı isteğiyle çalışacak. Hedef masaüstündeki Tools ekranı.

1. Ortak okuma katmanında çalışma alanı kökü, proje, servis ve yapılandırma sürümünü bağla. Ekran değişince eski sonuçları at.
2. Environment Inspector ile Docker için hesaplanan değerleri IDE çıktısıyla karşılaştır. Değerleri Go içinde tut. Service Dependency Map üzerinde Compose bağımlılıklarını ve ortam değişkenlerinden çıkarılan olası ilişkileri ayrı göster.
3. API Explorer ile seçilen yerel hedefte OpenAPI keşfi, endpoint araması ve kullanıcı onaylı HTTP istekleri sağla. Hedefi her istekte yeniden doğrula.
4. Chaos Testing için süreli, yalnızca loopback üzerinde dinleyen Go TCP proxy ekle. Gecikme, kesinti ve bant sınırını yalnızca açıkça bu porta yönlendirilen test bağlantılarına uygula.
5. Workspace Snapshot için çalışma alanı ayarlarını ve uygun Docker volume verilerini sürümlü manifest ile sakla. Geri yüklemeyi izole bir hedefe yap. Önce doğrula, sonra yayımla.
6. Her adımda birim testi ekle. Son aşamada entegrasyon, eşzamanlılık, hata enjeksiyonu ve yük testlerini yoğunlaştır.

## Kritik riskler ve kabul ölçütleri

**P0 / fatal** — Yanlış hedef, yanlış veri, sessiz eksiklik, kayıp ve sır sızıntısı sürüm engelidir. Belirsiz veri bilinmiyor olarak işaretlenir. Başarı yalnızca doğrulanan kapsam için raporlanır.

| Alan | Risk | Beklenen koruma ve test |
| --- | --- | --- |
| Ortak | Aynı adlı proje, varyant, eski ekran, değişmiş ayar | Kök ve sürüm kontrolü, geç gelen yanıtı atma, yeniden yükleme testi |
| Ortam | Boş ile eksik karışır, parola görünür, IDE ile çalışan süreç karışır | Anahtar varlığını ayrı karşılaştır, değerleri ve sırları loglama, hesaplanan ayarları açıkça etiketle |
| Harita | Alt dize eşleşmesi hayali trafik üretir | Tam host eşleşmesi, kaynak etiketi, döngü ve bilinmeyen servis testi. Trafik ölçümü iddiası yok |
| API | Yanlış porta yazma, yönlendirme, büyük yanıt, HTML enjeksiyonu | Açık hedef, sabit loopback, yönlendirme kapalı, zaman ve boyut sınırı, metin olarak gösterim. Port sahibinin kimliği tek başına porttan kanıtlanamaz |
| Chaos | Kalıcı kesinti, veri yazımı sırasında kopma, bağlantı sızıntısı | Ayrı test portu, süre sınırı, elle durdurma, bağlantı temizliği. Yalnızca atılabilir test verileriyle kullan |
| Snapshot | Canlı veritabanı, farklı Docker bağlamı, eksik arşiv, disk dolması, yol kaçışı | Yazıcıları durdur, kapsamı göster, sağlama toplamı ve şema kontrolü, canlı hedefin üzerine yazma. Başarısız kopyayı geçerli sayma |

Snapshot dosyaları sır içerebilir. Proje dışında kullanıcıya özel depolama kullan. Sağlama toplamı bozulmayı saptar, kaynağın güvenilirliğini ispatlamaz. Dosya kopyası tek başına veritabanı tutarlılığını garanti etmez. Harici servisler ve bind mount verileri ayrıca değerlendirilmelidir.

## Son doğrulama

Go testleri ve vet, Node arayüz testleri, büyük servis grafiği, paralel bağlantılar, zaman aşımı, bozuk manifest, değişmiş kaynak, yanlış çalışma alanı, yarıda kesilmiş geri yükleme ve Docker ile izole veri karşılaştırması. Çalıştırılmamış testler ve kapsam sınırları ayrıca kaydedilecek.

## Kullanım ve veri sınırları

Masaüstünde **Tools → Workspace Tools** (Türkçe arayüzde **Araçlar → Çalışma Alanı Araçları**) bölümünü açın. Sekmeler sırasıyla Bağımlılık Haritası, Ortam Karşılaştırma, API Gezgini, Kaos Testi ve Anlık Kayıtlar adlarını taşır. Kayıt, geri yükleme ve yedekleme sürerken başka bir ekrana geçebilirsiniz. Sonuç bulunduğunuz yerde bildirilir. Yenile düğmesi yapılandırmayı tekrar okur. İşlemler çalışma alanı ve sürüm işaretini denetler. Uygulama kalıcı ek container, bağımsız izleme sunucusu veya paket yöneticisi kurmaz.

### API Explorer

Seçilen yerel portta /v3/api-docs, /openapi.json, /swagger.json ve /v2/api-docs denenir. Swagger 2 ve OpenAPI 3 JSON desteklenir. Sunucu adresleri ve dış referanslar izlenmez. Yol, sorgu ve başlık parametrelerini doldurabilirsiniz. JSON gövdesi ve yanıt şemaları için belge içindeki JSON Pointer referansları çözülür. allOf, anyOf, oneOf ve iç içe diziler yapıları korunarak gösterilir. Döngüler işaretlenir. Dış referans, eksik hedef veya genişleme sınırının aşılması açık hata verir. Bu gösterim genel amaçlı bir JSON Schema doğrulayıcısı değildir. GET, HEAD, POST, PUT, PATCH, DELETE ve OPTIONS desteklenir. HTTPS sistemin güvendiği ve 127.0.0.1 adresine geçerli bir sertifika ister. Yönlendirmeler izlenmez.

- İstek gövdesi en fazla 1 MiB, UTF-8 yanıtı en fazla 2 MiB olur. İstemci zaman aşımı 8 saniyedir. Zaman aşımı işlemin sunucuda geri alındığını göstermez.
- Her hedef için ilk istek onay ister. Veri değiştiren yöntemler ile token veya özel başlık içeren istekler her seferinde onay ister. Aynı hedefe sonraki yalın GET, HEAD ve OPTIONS istekleri sormadan gönderilir.
- Son 30 istek yalnızca açık düzenleyicide tutulur. Sorgu, gövde, başlık ve token geçmişe eklenmez. URL yolu sır içerebilir. POSIX kabuğu için üretilen cURL örneği özel başlıkları ve tokenı maskeler. URL ve gövde açık kalır.
- Kullanılabilir başlıklar Accept, Content-Type, If-Match, If-None-Match, Idempotency-Key ve X- başlıklarıdır. Port sahibi bağımsız olarak doğrulanamaz. Sadece test kimlik bilgileriyle kullanın.

### Service Dependency Map ve Environment Inspector

Harita tüm servisleri ve doğrudan bağlantıları gösterir. Düz çizgi Compose bağımlılığı, kesikli çizgi ortam değerinden çıkarılan olası ilişkidir. Servis adına göre eşleşme yapılır. Ağ takma adları ve dış bağımlılıklar eksik kalabilir. Masaüstünün son durum ve CPU/RAM verileri kullanılır. **TCP bağlantılarını gözlemle** seçilen tek Linux konteynerindeki açık TCP bağlantılarını örnekler. Aynı çalışma alanı ve Docker ağı içindeki IPv4 adreslerini servislerle eşleştirir. Gözlem saati ve hedef port gösterilir. Paket içeriği okunmaz. Kısa bağlantılar kaçabilir. Dinleme portları ve paylaşılan ağ ad alanları filtrelenir. Açık bir soket, uygulama seviyesinde başarılı yanıt kanıtı değildir.

Ortam karşılaştırmasında sol sütun yapılandırma ve yerel override değerlerini içerir. Sağ sütunda IDE çıktısını, diğer bir servisin yapılandırmasını veya çalışan tek konteynerin Docker Config.Env listesini seçebilirsiniz. Başlangıç sonrası değerleri görmek için **Canlı süreç raporu** seçeneğini kullanın. Docker başlangıç verisi ile süreç raporu ayrı tutulur. Eksik, boş ve dolu ayrıdır. Değerler arayüze taşınmaz. Port, URL, host ve çözümlenmemiş değişken uyarıları ipucudur. Harici DNS adları geçerli olabilir.

#### Canlı süreç raporu

Konteyner içinde yalnızca servis kullanıcısının erişebildiği bir tmpfs dizinini /run/rihtim konumuna bağlayın. Uygulama kendi ortamı değiştiğinde ve inceleme sırasında 30 saniyeden daha sık aralıklarla /run/rihtim/environment.json dosyasını atomik olarak güncellesin. Çalışan süreçteki değişikliği uygulamanın kendisi bildirmelidir. Docker exec ile başlatılan farklı bir sürecin ortamı kullanılamaz. Go servislerinde `github.com/chtcngz/rihtim/pkg/labenv` paketinin `labenv.Publish("api", "MODE", "HTTP_PORT")` çağrısı bunu yapar. Anahtarları açıkça seçin ve gizli değerleri rapora dahil etmeyin.

Diğer dillerde aynı JSON biçimini kullanın. At alanı güncel UTC zamanı olmalıdır.

```json
{"Service":"api","At":"2026-12-22T12:00:00Z","Values":{"MODE":"debug","HTTP_PORT":"8080"},"Missing":["OLD_MODE"]}
```

Yalnızca bildirilen anahtarlar karşılaştırılır. Değerler Go tarafında maskelenir. Servis adı uyuşmayan, yeniden başlatma öncesine ait, 30 saniyeyi geçen ve 1 MiB sınırını aşan raporlar reddedilir. Kapsayıcıda head komutu gerekir.

### Chaos Testing

Hedef portu seçip test istemcisini geçici loopback proxy adresine bağlayın. Gecikme bağlantı kurulurken uygulanır. KiB/s sınırı bağlantı ve yön başınadır. Sıfır bant sınırını kaldırır. Kesinti bağlantıyı kapatır. En çok 32 eşzamanlı bağlantı ve 300 saniye desteklenir. En fazla 25 isimli senaryo yerel olarak saklanır. Servis hedefleri ve ortam değerleri kaydedilmez.

Compose projesinde hedefe başvuran IDE istemcisini seçerseniz Rıhtım yayımlanan TCP portuna ait ortam referanslarını geçici bir dosyada proxy adresine yönlendirir. İstemciyi bu dosya ile başlatın. Açık süreçlerin ve çalışan Docker servislerinin trafiği değişmez. Belirsiz bağlantılar, sabit portlar ve açık host_env çakışmaları reddedilir. Süre bittiğinde veya çalışma alanı değiştiğinde bağlantılar kapatılır ve dosya kaldırılır. İstemciyi normal ayarlarla yeniden başlatın. Ani uygulama kapanışında geçici dizinde rihtim-chaos-*.env kalabilir.

**Docker → Docker testi** için kaynak istemciyi ve hedefin konteyner portunu seçin. İki servis çalışır durumda, tek örnekli ve tam bir ortak Docker ağına bağlı olmalıdır. Rıhtım'ın Linux için derlenen küçük Go proxy'si kaynak konteynerin ağ ad alanında çalışır. Sadece o ad alanındaki 127.0.0.1 adresini dinler. Kaynak servis içindeki test istemcisini gösterilen geçici porta bağlayın. Hedefin host üzerinde port yayımlaması gerekmez. Mevcut soketler, DNS kayıtları ve ağ kuralları değiştirilmez. Süre sınırı proxy tarafından da uygulanır. Docker modu için önbellekte alpine:3.22 veya alpine:3.20 gerekir.

### Workspace Snapshot ve geri dönüş

Varsayılan kayıt rihtim.yaml veya eski eşdeğeri, tespit edilen Compose girdileri, env dosyaları ve varsa .rihtim/state.json içerir. Tek seviyeli varyantın ayarları ve taban yapılandırması ayrı saklanır. Kaynak kod, Git deposu, imaj katmanları, süreç ortamı, bind mount, anonim ve harici volume verileri kapsam dışıdır. Kök dışı dosyalar ve iç içe varyantlar reddedilir.

1. Docker verisi gerekiyorsa veritabanlarını temiz biçimde kapatın. Proje konteynerlerini durdurup silmeden bırakın. Veri kutusunu işaretleyin. Yardımcı işlem yereldeki alpine:3.22 veya alpine:3.20 imajını ağsız çalıştırır. İmaj indirilmez.
2. Proje etiketi, çalışma dizini, standart Compose adı, yerel volume sürücüsü, paylaşılan kullanım ve durdurulmuş konteynerler denetlenir. İşlem öncesi ve sonrası motor kimliği, konteyner başlangıç/bitiş bilgileri, bağlantılar ve veri hedefleri karşılaştırılır. İşlem sırasında motoru değiştirmeyin ve dışarıdan yazmayın.
   Bütün volume'ler arşivlendikten sonra hepsi bir kez daha okunur, dosyaların çekirdekteki değişim zamanları da baştakiyle karşılaştırılır. İçerik veya zaman farklıysa kayıt reddedilir. Aynı baytları yeniden yazan program da böylece fark edilir. Böylece kabul edilen kayıt, tüm volume'lerin aynı andaki içeriğidir. Motorun göstermediği bir yazıcı da bu şekilde fark edilir.
   Konteynerlerin kullandığı ama kayda girmeyen bind mount, harici ve anonim volume'ler kaydın içinde tek tek listelenir. Bu veriler yedeklenmez. Liste, silinmiş veya hiç oluşturulmamış konteynerleri kapsamaz.
   Sembolik bağ, özel dosya veya desteklenmeyen ad içeren volume kaydedilir, ancak yalnızca ham kopya olarak işaretlenir. Kayıt sırasında ve listede volume ile engel olan ilk öğe gösterilir. Bu kayıtta ayrı çalışma alanına ve yerinde geri yükleme kapalıdır. Bu işaret eklenmeden önce alınan kayıtlarda engel geri yükleme sırasında bildirilir.
3. **Dosyaları klasöre çıkar** seçeneği dosyaları ve tar.gz arşivlerini bağımsız bir klasöre çıkarır. Hem okunan hem yazılan dosyalar SHA-256 ile doğrulanır. Bu ham kopya özgün proje adını korur.
4. **Ayrı çalışma alanına geri yükle** seçeneği rastgele yeni bir proje adı oluşturur. Arşivler yeni volume'lere çıkarılır. İçerik, yollar, sahiplik, izinler ve boyutlar tekrar okunarak karşılaştırılır. Özel dosya, sembolik bağ, farklı motor veya desteklenmeyen volume eşlemesi işlemi durdurur. Hata halinde yalnızca kurtarma etiketi doğrulanan yeni volume'ler kaldırılır. CLI ilk açılış temizliği kurtarılan kopyada kapatılır.
5. Başlatmadan önce bind mount, mutlak yollar, dış servisler, container_name ve portları kontrol edin. Hizmetler otomatik başlamaz. **Özgün çalışma alanına dön** düğmesi aynı uygulama oturumunda geri dönüş sağlar. Daha sonra Workspaces listesinden özgün projeyi açabilirsiniz. İki proje arasında sonradan oluşan yazmalar birleştirilmez.

Kayıtlar kullanıcı yapılandırma dizininin altındaki `rihtim/snapshots/<kök özeti>/<manifest özeti>` klasöründe saklanır. Windows'ta başlangıç dizini genellikle %APPDATA% olur. **Arşivler şifrelenmez.** Otomatik silme yoktur. Disk alanını ve erişim izinlerini denetleyin. Ani kapanıştan kalan .pending-* ve .restore-* dizinleri geçerli kayıt olarak listelenmez. Kurtarma sırasında işletim sisteminin kapanması sahipsiz recovery-* volume bırakabilir.

#### Yerinde geri yükleme

Bu seçenek özgün çalışma alanındaki dosyaları ve seçili kayıttaki volume içeriklerini değiştirir. Tüm yazıcıları durdurun. Proje adını birebir yazın ve kapsamı onaylayın. Varyantlar, değişmiş girdi listesi, değişmiş volume kümesi, doğrulanamayan motor veya uyumsuz konteynerler için yerinde işlem reddedilir. Yalnızca yapılandırma içeren kayıt Docker verisini değiştirmez. Bu durumda bile projenin durdurulduğunu doğrulamak için çalışan bir Docker motoru gerekir.

Önce doğrulanmış yeni bir güvenlik kaydı oluşturulur. İşlem öncesinde, sırasında ve sonrasında hedefler denetlenir. Arşivler ayrı dizinde açılır ve içerik geri okunur. Olağan bir hata halinde güvenlik kaydı kullanılarak değiştirilen hedefler geri alınır. Güvenlik kaydı başarılı işlemden sonra da saklanır. İşletim sistemi çökmesi veya geri alma hatasında .in-place günlüğü yeni yerinde işlemleri engeller. İçindeki safety kimliğiyle güvenlik kaydını ayrı projeye kurtarıp veri kontrolü yapın. İşlem sürerken veya doğrulama tamamlanmadan kilidi silmeyin. Docker ve dosya sistemi arasında dağıtık bir işlem yoktur.

Yerinde işlem boyunca Docker olayları izlenir. Volume'e kısa süre bağlanıp çıkan bir konteyner bile işlemi durdurur. Yazma başlamadıysa hiçbir şey değişmez, başladıysa güvenlik kaydına dönülür. Olay akışı izlenemiyorsa işlem başlamaz. Araya giren konteynerin yazdıkları korunmaz. Volume dosyalarına doğrudan yoluyla yazan bir program içerik ve değişim zamanı karşılaştırmasıyla fark edilir. Son karşılaştırma ile yazmanın başlaması arasındaki kısa aralıkta (bir konteynerin açılma süresi) yazdıkları gözden kaçabilir.

Süre sınırı volume boyutuna göre artar: 30 dakikaya her 100 MiB için 2 dakika eklenir. Aynı sınır geri alma için de geçerlidir.

Arşiv önce aynı volume içinde geçici bir dizine açılır. Bu nedenle Docker diskinde yeni içerik kadar boş alan gerekir. Yer yetmezse geçici dizin silinir ve canlı veri yerinde kalır. İptal veya süre aşımında yardımcı konteynerin kapandığı doğrulanmadan geri alma başlamaz. Yerinde işlem sürerken uygulamadaki dosya kaydetme, konteyner, volume, yedek, temizlik ve Docker bağlamı işlemleri reddedilir. Bunlardan biri sürüyorsa yerinde işlem başlamaz. Zamanlanmış yedekler ve otomatik temizlik de aynı kilide bağlıdır. İşlem sırasında başlamazlar, zamanı gelmiş sayılıp sonraki dakikada yeniden denenirler. Kilit yalnızca bu uygulamayı kapsar. CLI veya başka bir araçla yapılan değişikliği önlemez.

#### Çalışan veritabanını yedekleme

Workspace Snapshot (Anlık Kayıtlar) panelinde servisi ve PostgreSQL ya da Redis türünü seçin. **Çalışan veritabanı yedeği** tek veritabanı için ayrı bir mantıksal dışa aktarımdır. Sonuç ve SHA-256 manifesti çalışma alanının snapshot dizinindeki .logical altında saklanır. Bu dosyalar yerinde volume arşivi olarak kullanılamaz.

- PostgreSQL için yerel Unix soketi, POSTGRES_USER ve POSTGRES_DB kullanılır. pg_dump özel biçim çıktısı pg_restore ile baştan sona okunur. Rol ve tüm küme yedeği sağlanmaz.
- Redis için yerel redis-cli ile RDB alınır ve redis-check-rdb doğrulaması yapılır. Araçların konteynerde kurulu olması ve yerel kimlik doğrulamasının çalışması gerekir. RDB oluşturma ek bellek ve disk kullanabilir.
- Kafka için çalışan kümeden eşzamanlı volume kopyalama desteklenmez. Temiz kapatılmış tek broker ve üç düğümlü küme ile çevrimdışı geri yükleme test edildi.

## Test kapsamı

- Windows'ta gerçek Docker ile bağımsız PostgreSQL 17, Redis 7 ve Kafka 3.9.1 örneklerine veri yazıldı. Yeni volume'lerle başlatılan örneklerden aynı veriler geri okundu. Gerçek Compose istemcisinin yeni volume'ü bağlaması, çalışan konteynerde kaydın reddi ve çalışma zamanı ortamının maskelenmesi kontrol edildi.
- Linux'ta ağsız Go konteynerinde üç tur yarış algılama, 1 MiB tmpfs üzerinde ENOSPC, alt süreç kapanması ve bozuk arşiv testleri yapıldı. Windows'ta 48 TCP bağlantısı altında süre sonu, eşzamanlı açma ve durdurma, HTTPS sertifika doğrulaması, varyant ve geçici IDE ortamı test edildi.
- Edge testi için `node scripts/perf/lab-smoke.cjs <tarayıcı-yolu>` kullanılır. Gerçek Wails bağlarıyla izole Windows WebView2 testi için `go test -tags desktop,production,labwebview ./cmd/rihtim-desktop -run TestLabWebView -count=1` çalıştırılır. Geçici çalışma alanı ve ayrı WebView profili kullanılır.
- Yük testi için RIHTIM_LAB_SOAK=1 ile `go test ./internal/lab -run TestWorkspaceSoak -v -count=1` çalıştırılır. İlk iki dakikalık Windows koşusunda 250 servis ve 2.267 inceleme/proxy döngüsü sonunda GC sonrası Go heap 1.138.664 bayttan 1.040.872 bayta indi. Bu ölçüm tüm masaüstü uygulamasının toplam belleğini göstermez.

- CPU profili alınan ikinci koşuda 120,04 saniyede 2.278 döngü tamamlandı. Go CPU örnekleri toplam 5,78 saniye tuttu. GC sonrası heap 1.857.600 bayttan 1.983.856 bayta çıktı. İki dakika uzun süreli bellek sızıntısı olmadığını ispatlamaz.
- Tam Go ve Node testleri, go vet, Windows production derlemesi ve gerçek WebView2 testi geçti. WebView2 testi çalışma alanı araçlarını izole bir pencerede çalıştırır. Sistem tepsisi ve uygulamanın tüm açılış akışı bu testin dışında kalır.

- Ek gerçek Docker testlerinde aynı proje içindeki TCP bağlantısı gözlemlendi. Kaynak konteynerden geçici proxy üzerinden veri gönderildi ve oturum bittiğinde dinleyici kapandı. Canlı PostgreSQL ve Redis çıktıları ayrı veritabanı veya konteynere yüklenerek örnek kayıtlar doğrulandı. Yerinde işlem sırasında volume yazımından sonra hata üretilerek eski verinin geri geldiği denetlendi.
- WebView2 kontrolü yerel şema referanslarının arayüzde çözülmesini ve yanlış proje adının yerinde işlem düğmesini etkinleştirmemesini de denetler.

**Kalan P0 sınırları** — Dosya sistemi, Docker ve uygulama dışı bağımlılıklar arasında atomik işlem sağlanamaz. Bu kontroller güç kaybı için tutarlılık garantisi vermez. Yerel sürücü dışındaki volume'ler reddedilir. Çok düğümlü kurulumlardan üç düğümlü Kafka ile birincil ve replikalı PostgreSQL test edildi. Diğerleri aynı yöntemle kaydedilir, ancak denenmedi. Bütün düğümlerin aynı projede ve durdurulmuş olması gerekir. Başarıyla doğrulanmış bir deneme kurtarması olmadan bu özelliği tek yedek olarak kullanmayın.
