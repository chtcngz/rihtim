# Traefik Studio veri doğruluğu kontrol planı

Bu liste geliştirme sonrası kabul testi içindir. Karşılıkları ve kalan sınırlar sondaki "Kabul değerlendirmesi" bölümündedir. İşaretlenmemiş maddeler tam karşılanmamıştır. Her koşuda commit, işletim sistemi, Docker context, Compose ve Traefik sürümü, log ayarları ve gözlem aralığı kaydedilmeli. Kanıtlarda gerçek kullanıcı verisi kullanılmamalı.

## V1 için referans deney

İki ayrı Compose projesinde aynı isimli servisleri çalıştır. Traefik JSON access loglarını standart çıktıya yazdır. Test istemcisinden benzersiz yollarla sırasıyla 80 başarılı, 15 bulunamayan ve 5 sunucu hatası dönen istek yolla. Arka plan trafiğini ayrı tut. İstemci çıktısını, gateway kayıtlarını ve hedef servis loglarını sakla. Studio ile aynı zaman aralığı ve aynı kayıt kümesini karşılaştır.

- [x] **Kapsam** Her test yolu doğru projede tam bir kez görünmeli. Aynı URL'ye aynı anda gelen iki gerçek istek birleşmemeli. Gateway'i atlayan çağrılar görünmemeli. Log filtreleri, tamponlama ve sınırlı geçmiş nedeniyle eksik örnekler tüm trafik gibi sunulmamalı.
- [x] **Durum kodu** İstemciye giden DownstreamStatus esas alınmalı. OriginStatus ayrı gösterilmeli. Middleware yanıtı, eşleşmeyen router, bağlantı hatası ve timeout için 0 veya eksik origin başarılı yanıt sayılmamalı. Referans kümede 4xx oranı %15 ve 5xx oranı %5 olmalı.
- [x] **Süre ve zaman** Duration nanosaniyedir. 1500000 değeri 1,5 ms olmalı. OriginDuration ile karıştırılmamalı. UTC, saat dilimi, gecikmiş kayıt ve sırasız bitiş denenmeli. Başlangıç ve tamamlanma zamanı ayrılmalı.
- [x] **İstatistikler** 1–100 ms sentetik kümesinde en yakın üst sıra yöntemiyle P95 = 95 ms ve P99 = 99 ms. Boş küme, tek kayıt ve pencere sınırlarını dene. RPS eklenirse sabit gözlem süresini kullan. Eksik pencereyi belirt.
- [x] **Gerçek hedef** IDE'yi açıp kapatırken aynı rotaya istek gönder. Geçmiş isteklerin hedefi sonradan değişmemeli. ServiceAddr yoksa tahmin yapılmamalı. Retry durumunda tek kayıt tüm denemelerin kanıtı sayılmamalı.
- [x] **Ayrıştırma** Normal uygulama logları, bozuk JSON, eksik alan, taşan süre, yanlış biçim ve dosyaya yönlendirilmiş loglarla dene. Okuma hatası ve sıfır trafik ayırt edilmeli. Hatalı veri metriklere sıfır olarak girmemeli.
- [x] **Yaşam döngüsü** Yenileme, yavaş Docker, sekmeden çıkış, context ve workspace değişimi, gateway yeniden yaratma ve log rotasyonunda eski yanıt yeni ekrana yazılmamalı. Kayıt seçimi başka isteğe kaymamalı.
- [x] **Gizlilik** Sentetik Authorization, Cookie, query token, body ve HTML içeren kayıtlarla dene. Gizli alanlar arayüze veya kalıcı depoya taşınmamalı. URL yolundaki kişisel veriyi ayrıca değerlendir. HTML metin olarak görünmeli.
- [x] **Yük** Aynı trafikle Studio kapalı ve açıkken CPU, RAM, Docker çağrı sayısı ve P95 karşılaştırılmalı. Pencere kapasitesini aşan trafikte bellek sınırlı kalmalı. Kapanışta okuma durmalı.

## Sonraki fazlar

V2–V5 kanıtları belgenin sonundadır. Aşağıdaki maddeler tamamı kanıtlanana kadar açık kalır.

- [x] Route değişikliklerinde öncelik, provider, TLS ve middleware sırası çalışır Traefik API çıktısıyla karşılaştırılmalı. Geçersiz değişiklik geri alınabilmeli.
- [x] Replay ve mirroring işlemlerinde ödeme gibi yan etkiler, kimlik bilgileri ve tekrarlanan yazmalar kontrol edilmeli. Eksik gövdeyle birebir tekrar iddiası yapılmamalı.
- [ ] IDE ve Docker birlikte çalışırken Kafka tüketicileri ve zamanlanmış işler çift çalışmamalı. Mock ve hata simülasyonu süre bitiminde temizlenmeli.

Her madde için beklenen sonuç, gözlenen sonuç, kanıt ve varsa düzeltme kaydedilmeli. Birim testleri canlı ortam kontrolünün yerine geçmez.

## İlk geliştirme sonrası kanıtlar

22 Aralık 2026, Windows amd64, Docker Desktop Linux Engine 29.9.3, Traefik v3.6. Çalışma ağacının tabanı `297aa1a`. Test geçici bir konteyneri Compose proje ve servis etiketleriyle başlatıyor. Compose CLI kullanılmıyor.

| Deney | Beklenen ve gözlenen | Kapsam sınırı |
| --- | --- | --- |
| `TestStudioE2ETraefik` | 80 × 200, 15 × 404 ve 5 × 502. 100 farklı yol backend örneğinde birer kez bulundu ve kodları eşleşti. | Tek proje ve tek gateway. Hazırlık istekleri karşılaştırmadan çıkarıldı. |
| `TestStudioSample` | 1.500.000 ns → 1,5 ms. Aynı iki satır korundu. Dört geçersiz satır elendi. Sentetik gizli değer JSON çıktısında yoktu. | Sentetik veri. URL yolunun kendisi görünür. |
| `tests/studio.test.cjs` | P95 95 ms, P99 99 ms, 4xx %15, 5xx %5. Örtüşen örneklerde satır sayısı sabit kaldı. | Node içinde arayüz mantığı. Gerçek WebView testi bekliyor. |

İlk koşuda Traefik'in dahili `ping@internal` servisi loga girmedi. Yalnızca test konteynerine `--accesslog.addinternals=true` eklendi. Gerçek projelerde log filtreleri ve dahili servis ayarları örnek kapsamını değiştirir.

## Son doğrulama

22 Aralık 2026 tarihinde 29 Node testi, Go paket testleri, `go vet` ve Windows masaüstü derlemesi geçti. Headless Edge üzerinde sentetik 5.000 kayıtla sayfalama, seçili isteğin ayrıntısı, trafik haritası, geçmişi saklama ve temizleme doğrulandı. Bu koşuda Wails bağlantısı taklit edildi.

### Gerçek WebView2 ve Docker ile yük testi

Windows üzerinde depo kökünde `node scripts/perf/studio.mjs` çalıştırıldı. Betik Go derlemesine geçici bir test sürücüsü ekler. Rıhtım'ın kendi Wails bağlantısını, WebView2 arayüzünü ve gerçek Docker loglarını kullanır. İki geçici Traefik v3.6 konteyneri farklı Compose proje etiketleriyle aynı servis adını taşır.

| Aşama | İstek | Süre | İstemci P95 | CPU süresi | Sonda çalışma kümesi |
| --- | ---: | ---: | ---: | ---: | ---: |
| Studio kapalı | 4.000 | 10,00 sn | 11,90 ms | 0,92 sn | 467,6 MiB |
| Studio açık, geçmiş kaydı açık | 4.000 | 10,00 sn | 7,35 ms | 3,50 sn | 530,5 MiB |
| Kapasite kontrolü | 1.600 | 4,01 sn | 13,24 ms | 2,23 sn | 551,6 MiB |

İstemci 100 ms arayla 40 eşzamanlı istek gönderdi. CPU süresi ve çalışma kümesi uygulama ile WebView2 alt süreçlerinin toplamıdır. Açık aşamada test sürücüsü yerel geçmişi de okur. Tek sıralı koşu ısınma etkisini ayırmaz. Düşük P95 hızlanma kanıtı değildir. Çalışma kümesi bir anlık ölçümdür ve paylaşılan sayfaları birden fazla kez sayabilir.

- [x] Açık aşamadaki 3.200 adet 200, 600 adet 404 ve 200 adet 502 yanıtının her biri doğru yolla eşleşti. Sorgu parametresindeki test değeri kaydedilmedi.
- [x] Haritada üç farklı rota grubu görüldü. İkinci projenin deneme isteği geçmişe girmedi.
- [x] Ek yük sonrasında 5.000 farklı kayıt kimliği kaldı. Açılmadan önce Studio sorgusu yoktu. Açıkken 10 okuma yapıldı, kapanışı izleyen üç saniyede yeni sorgu gelmedi.

Studio okuma sayısı Wails çağrılarını ölçer. Docker Engine isteklerini doğrudan saymaz. Uzun süreli bellek eğilimi, log rotasyonu ve IDE geçişleri bu testin kapsamı dışındadır.

## Studio'yu elle deneme

Mevcut `rihtim.yaml` dosyasında `gateway.static` altına aşağıdaki ayarı birleştir. Zaten bir dosyaya yazan log ayarı varsa mevcut tüketicileri kontrol et. Studio yalnızca Docker log akışını okur.

```yaml
gateway:
  static:
    accessLog:
      format: json
```

Traefik sekmesinden uygula. Bu işlem gateway'i yeniden oluşturur. Ardından Eklentiler → Traefik Studio → Aç yolunu izle. Bir isteği seçmek okumayı durdurur, ayrıntı kapanınca okuma sürer. Filtre, hem listeyi hem istatistikleri değiştirir. En yeni log satırı üsttedir. Gösterilen saat isteğin başlangıcıdır ve bilgisayarın saat dilimindedir. UTC değeri ayrıntılarda yazar. Bugünden önceki isteklerin üstünde günü yazar.

## İkinci geliştirme turu

- İlk açılışta son 200 satır alınır. Sonraki sorgular Docker'ın verdiği son log zamanından devam eder. Aynı sınır kaydı iki kez okunabilir. Konteyner, zaman ve izin verilen alanlardan üretilen kimliğin tekrar sayısı karşılaştırılır. Aynı iki isteğin ikisi de korunur.
- Gerçek Traefik testinde ilk 100 istekten sonra yapılan 250 ek çağrı bir sonraki sorguda görüldü. İki sorgu arasında 5.000 satır aşılırsa geçmiş eksik olabilir. Log rotasyonu ve filtreler de kayba yol açabilir.
- Ekranda en çok 5.000 istek tutulur. İstatistikler filtrelenmiş geçmişi kapsar. En yoğun saniye, aynı UTC saniyesinde başlayan en yüksek kayıt sayısıdır. Eksik kayıtlardan hız tahmini yapılmaz.
- Harita gözlenen router, servis ve adres üçlülerini gruplayarak gösterir. Eksik hedefler tahmin edilmez. Harita gateway dışındaki çağrıları kapsamaz.
- Cihazda saklama seçilirse WebView yerel deposunda Docker bağlantısı, çalışma alanı ve proje adına bağlı kayıt tutulur. Yollar şifrelenmez. Seçimi kaldırmak depodaki kopyayı siler. Geçmişi temizlemek Docker loglarını silmez.
- GET ve HEAD için kullanıcı onayıyla yerel HTTP gateway'inde aynı yol tekrar çağrılır. Özgün Host, sorgu parametreleri, başlıklar ve gövde taşınmaz. Yönlendirme izlenmez. Host tabanlı rotalar farklı sonuç verebilir. `TestStudioRepeat` yönlendirmeyi ve desteklenmeyen isteklerin reddini doğrular.

## V2–V5 kanıtları

22 Aralık 2026, Windows amd64, Docker Desktop, Traefik v3.6. İki test de gerçek konteynerlerle çalışır.

| Deney | Gözlenen | Kapsam sınırı |
| --- | --- | --- |
| `TestStudioLive` | IDE ve Docker ayrımı, TLS, CORS başlığı, mock süresinin dolması, inspect maskelemesi, chaos, Jaeger kaydı, geçersiz middleware sonrası geri dönüş, boş kurala dönüş. | Doğrudan servis tanımlı tek workspace. |
| `TestStudioOverrideLive` split | %30 ağırlıkla 100 istekte ikinci servise 28–32 istek ulaştı. Servis logları istemcinin gördüğü yanıtlarla eşleşti. | Sıralı istek, sağlıklı servisler. |
| `TestStudioOverrideLive` mirror | 40 isteğin tamamı ana servise, %50 ile 18–22 kopya ikinci servise ulaştı. İstemciye yalnızca ana servisin yanıtı döndü. | Yalnızca GET. |
| `TestStudioOverrideLive` limit ve CORS | Sınırı aşan istekler 429 aldı ve servise ulaşmadı. İzinli origin preflight yanıtında başlığı aldı, farklı origin almadı. Preflight servise ulaşmadı. | Tek istemci adresi. |
| `TestStudioOverrideLive` context | Uygulama başladıktan sonra aktif Docker bağlantısı yanıt vermeyen bir adrese çevrildi. Uygulama ve geri alma ilk engine üzerinde tamamlandı. | Gerçek ikinci engine aşağıdaki satırda. |
| `TestStudioApplyStaysOnItsEngine` | Masaüstünün `StudioApply` çağrısı sürerken context, `docker:29.1.4-dind` ile açılan ikinci engine'e çevrildi. Uygulama, geri alma ve yardımcı temizliği ilk engine'de tamamlandı. İkinci engine'in konteyner, volume ve network listesi değişmedi, olay kaydı boş kaldı. | Geçiş, ayar dosyası yazıldıktan hemen sonra yapılır. İkinci engine aynı makinededir. |
| `TestStudioOverrideLive` gateway | Silinip yeniden yaratılan gateway rotaları geri aldı. | Süreli kural içermiyor. |

`TestStudioOverrideLive`, içe aktarılmış Compose dosyası, projenin kendi Traefik servisi, özel network ve bir variant kullanır. Variant ayarlarının base klasörüne yazılmadığı da doğrulandı.

### Bu turda bulunan hatalar

- Uygulama sürerken Docker context değişirse sonraki komutlar yeni engine'e gidiyordu. İşlem artık başladığı engine'e sabitlenir. Sabitleme kapatıldığında komutlar ikinci engine'de volume ve network oluşturdu, aynı etiketli yardımcı konteyneri sildi.
- Yöntem seçilmiş CORS rotaları tarayıcının `OPTIONS` ön isteğini almıyordu. Rota artık o yöntemin ön isteğini de yakalar. Başlık eşleşmesi olan rotalar için uyarı gösterilir.
- Hiçbir rotada middleware yoksa üretilen boş `middlewares` bölümü yüzünden Traefik dosyanın tamamını reddediyordu. Bölüm artık yazılmıyor. Önceki testlerin hepsinde en az bir middleware olduğu için hata görünmemişti.

- Bir kuralın hedefi olan servisin adı `rihtim.yaml` içinde değişince workspace hiç başlatılamıyordu. Bozuk `studio.json` ve sonradan eklenen tracing veya log dosyası ayarı da aynı sonucu veriyordu. Artık yalnızca uymayan ayar dışarıda kalır ve adıyla uyarılır. Studio'dan kaydederken doğrulama katıdır.
- Yeni rotada mod chaos seçilince hata kodu 200 kalıyordu. Artık 503 önerilir.

### Gerçek arayüz

`node scripts/perf/studio-ui.mjs` gerçek masaüstü uygulamasında düğmelere basarak geçersiz adın reddini, Apply, mock, hatalı ayarın geri alınması, geçmişten dönüş, inspect, iz, istek oluşturucu, silme ve trafik listesini doğruladı. Betikte onay penceresi otomatik kabul edilir.

### Traefik sürümleri

`RIHTIM_TEST_TRAEFIK=traefik:v2.11` gibi bir değerle `TestStudioOverrideLive` başka sürümlerle koşar. v2.11, v3.6 ve v3.8 geçti. v3.0'da yalnızca `@docker` adımı kaldı, çünkü v3.0'ın Docker sağlayıcısı Docker 29 ile bağlantı kuramıyor. Bu denemede bulunan hatalar: `mirrorBody` alanı v2.11 ve v3.0'da tüm dosyanın reddine yol açıyordu, v2 başlık eşleşmesini `Headers` adıyla bekliyordu ve v2'de OTLP izleme açılabiliyordu. Üçü de düzeltildi.

### Linux

`TestStudioLive` ve `TestStudioOverrideLive`, Linux için derlenip geçici bir `docker:29.1.4-dind` içindeki engine ile root olarak koştu ve geçti. Masaüstü arayüzü Linux'ta denenmedi.

### Uzun yük testi

`node scripts/perf/studio.mjs --soak` çıkış kodu 0 ile bitti. 48.000 ek istek altı turda gönderildi. Tur P95 değerleri 14,1–18,8 ms, çalışma kümesi 516–574 MiB aralığında kaldı ve turlar boyunca sürekli artmadı. Log dönüşü sonrasında listede son turdan 5.000 farklı istek vardı. Kapanıştan sonra okuma durdu. Bu koşu boş `middlewares` düzeltmesinden önce yapıldı. Düzeltme log okuma yoluna dokunmaz.

Sürüm düzeltmelerinden sonra, arayüz turundan önce tekrarlandı ve yine 0 ile bitti. Altı turun P95 değerleri 5,9–60,9 ms, çalışma kümesi 503–576 MiB. Arayüz turundan sonra yalnızca kısa yük testi koştu ve geçti.

### Arayüz turu

22 Aralık 2026. Pencereler yeniden düzenlendi. Bu turda bulunan ve testi yazılan doğruluk hataları:

- Az sayıda hata `0.0%`, hepsi hatalı olmayan küme `100.0%` görünüyordu. Artık `<0.1%` ve `>99.9%`.
- `rihtim.yaml` içinden çıkarılmış servis formda boşalıyor ve sonraki Uygula'da kayboluyordu. Dışarıda kalan rota yürürlükteymiş gibi görünüyordu. `StudioSettings.LeftOut` bunları adlandırır.
- Temizleme sorusu açıkken gelen istekler de siliniyordu. "4xx" filtresi yolu da arıyordu.
- Ayrıntı açıkken filtre yazılınca okuma duruyordu. Elle duraklatılan okuma araçlardan dönünce başlıyordu.
- Değişiklik yokken Uygula kapalı olduğu için süresi dolan rota yeniden başlatılamıyordu.

`tests/studio.test.cjs` içindeki rastgele kullanım testi 60 tohumda 2.400 adım atar. Listeyi, istek sayısını, 5xx oranını ve P95'i log'dan ayrıca hesaplanan değerlerle karşılaştırır. Koda bilerek konan altı hatanın altısı da bu testi kırdı.

`scripts/perf/studio-ui.mjs` süreli rotanın ekrandaki bitişini gerçek yanıtla da karşılaştırır. Betik, aynı anda üç kopya koşarken 6 denemenin 3'ünde kaldı. Sekmeyi yüklenmeden yeniden açıyordu ve 410 yanıtını bekliyordu, oysa rota kısa süre sonra kalkar. Düzeltmeden sonra aynı koşulda 6'da 6 geçti. Tek başına koşarken bir kez alınan ilk hatanın mesajı kaydedilmedi.

### Açık kalanlar

- Süreli kuralın süresi Apply anında başlar. Çok kısa kurallar konteynerler hazır olmadan bitebilir.
- Dashboard portu yoksa canlı doğrulama ve otomatik geri alma yapılmaz.
- Log rotasyonunun yol açtığı kayıpların tamamı tespit edilemez.
- Paralel modda Kafka tüketicileri ve zamanlanmış işler çift çalışabilir. Bu durum engellenmez, yalnızca uyarı verilir.
- Tam gövdeyle replay, sertifikanın güven deposuna eklenmesi ve servislerin otomatik enstrümantasyonu kapsam dışıdır.

## Kabul değerlendirmesi

22 Aralık 2026. İşaret, maddenin yazılan sınırlar içinde bir testle karşılandığını gösterir.

| Madde | Kanıt | Kalan sınır |
| --- | --- | --- |
| Kapsam | `TestStudioAccuracyLive`: aynı URL'ye eşzamanlı 25 istek 25 kayıt oldu. Proje ayrımı yük testinde doğrulandı. | Gateway'i atlayan çağrılar görünmez. Liste tüm trafik değildir. |
| Durum kodu | 200, 404, 502, 429, 504 ve istemcinin yarıda kestiği istek. 429 kaydında origin durumu boş. 2 saniyelik sınırda 504, 2.001 ms olarak göründü. | Zaman aşımında Traefik origin durumunu da 504 yazar. Bu değer servisin yanıt verdiğini göstermez. |
| Süre ve zaman | Önce başlayıp sonra biten istek doğru başlangıç ve süreyle göründü. Saat dilimi `TestStudioSample` içinde. | Liste bitiş sırasındadır, saat başlangıcı gösterir. |
| İstatistikler | P95, P99, boş küme, tek kayıt ve 5.000 sınırı. | Yalnızca eldeki kayıtları kapsar. |
| Gerçek hedef | Servis IDE'ye geçince eski kayıt `api:3000`, yeni kayıt `host.docker.internal` gösterdi. Yarısı kapalı servise giden split rotada retry olmadan 10 istekten 5'i 502 aldı, retry ile 10 kaydın tümü 200 ve çalışan servisi gösterdi. | Başarısız denemeler görünmez. Traefik v3.6 yeniden denediğinde bile logda `RetryAttempts: 0` yazdı. Alan yanıltıcı olduğu için arayüze eklenmedi. |
| Ayrıştırma | Bozuk satırlar elenir. Okuma hatası ile sıfır trafik arayüzde ayrı görünür. | Dosyaya yazılan log okunmaz, arayüz yönlendirme gösterir. |
| Yaşam döngüsü | Geç gelen yanıt başka workspace veya context'te gösterilmedi. Seçim kaymadı. Yeni gateway eski kayıtları tekrar okutmadı. | Rotasyon kayıplarının tamamı fark edilemez. |
| Gizlilik | Gateway tüm başlıkları loglarken Authorization, Cookie ve sorgu değeri arayüze geçmedi. | URL yolundaki kişisel veri görünür. Inspect yalnızca bilinen gizli alan adlarını maskeler. |
| Yük | Yük ve soak testleri. | Docker Engine isteği doğrudan sayılmadı. |
| Rotalar | Öncelik, provider, TLS ve middleware sırası Traefik API ile eşleşti. Serviste görülen yol da doğrulandı. Geri alma canlı denendi. | Dashboard portu yoksa doğrulama ve buna bağlı geri alma yok. Çok sayıda konteynerin açılıp kapandığı bir engine'de `@docker` middleware'i geç yüklendi ve doğru bir değişiklik bir kez geri alındı. Bu rotalarda doğrulama artık en az 30 saniye sürer. `TestStudioOverrideLive` middleware'i 22 saniye geç başlatır. |
| Replay ve mirroring | Replay sorgu, başlık ve gövde taşımaz. Mirror yalnızca GET ve HEAD kabul eder. | GET ile yan etki üreten servisler yine etkilenir. |
| Çift çalışma ve temizlik (açık) | `switch: true` serviste IDE açılınca konteyner durdu. Süresi dolan mock, yeni gateway'de geri gelmedi. | Paralel modda çift çalışma engellenmez. Süreli kuralların uygulama kapanınca süreleri dolana kadar (en çok bir saat) kalması bilinçli karardır ve kılavuzda yazılıdır. |
