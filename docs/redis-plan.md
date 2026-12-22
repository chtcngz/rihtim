# Rıhtım içinde Redis arayüzü — geliştirme ve doğrulama planı

**Durum** Redis 7 için koleksiyonlar, Stream, analiz ekranları ve gelişmiş bağlantılar uygulandı. RedisInsight ve datacc erişimi korundu.
**Öncelik sırası** Doğru hedef ve doğru veri → güvenli düzenleme → kaynak tüketimi → özellik kapsamı

Workspace servisinden veya Docker ayrıntılarından **Redis’e göz at** ile bağlanılır. Harici sunucu için sol menüde **Redis** seçilir. Her değişiklik için Go katmanı ayrıca onay ister. Eksik String önizlemesi, ikili metin veya satır sonu dönüşümü riski olan String değerleri düzenlemeye açılmaz.

[Geliştirme sonu risk ve kanıt listesi](redis-review.md) her aşamanın testlerini ve yayın kararını kaydeder.

## Uygulanan tasarım

**Yeni anahtar** ile String, Hash, List, Set, Sorted Set veya Stream oluşturulur. Anahtar adı 256 bayt, metin girdisi 64 KiB ile sınırlıdır. JSON görünümü sayıların yazımını ve yinelenen alanları korur. Düzenleyici ham metni açar.

**Öğe yaz** ile Hash alanı, Set üyesi, ZSet üyesi ve puanı, List indeksi veya Stream alanı girilir. List indeksini boş bırakmak sona ekler. Stream girdileri yeni kimlikle eklenir. Silme kayıt kimliğiyle yapılır. List içinde aynı değerin ortadaki bir kopyası kesin olarak seçilemiyorsa silme reddedilir. Koleksiyonda en çok 4.096 öğe ve 1 MiB sınırı içinde tam DUMP çıktısından bir karşılaştırma değeri alınır. Sayfa dışındaki değişiklikler de kontrol edilir.

**Klasörler** yüklenen anahtarları iki nokta işaretine göre gruplar. **İstatistikler** sunucu, CPU, bellek ve bağlantı sayaçlarını gösterir. **Bellek** eşleşen anahtarlardan örnek alır, tür başına kullanım ve en büyük 100 anahtarı gösterir. Otomatik tarama en fazla 100 sayfa, 5.000 anahtar veya 2 MiB kodlanmış anahtar adı işler. **Yavaş sorgular** son 50 kaydın komut adını ve süresini gösterir. Argümanlar gizlenir.

**Konsol** ekranda listelenen okuma komutlarını çalıştırır. Yazma işlemleri onaylı düzenleyicilerden geçer. **Pub/Sub** tek kanala abone olur, son 50 mesajı tutar ve onayla mesaj yayınlar. Kanallar DB'ler arasında ortaktır. Docker aboneliği beş dakika ile sınırlıdır, yeniden abone olunabilir.

[Oturum yöneticisi](../cmd/rihtim-desktop/redis.go) son okumaya ait veriyi Go tarafında tutar. [Atomik değişiklik betiği](../internal/explorer/redis_change.lua) Redis süreç kimliğini, türü, özgün değeri ve mutlak bitiş zamanını kontrol edip aynı işlemde tek bir değişiklik uygular. Bu seçim, aşağıdaki ilk plandaki WATCH ve bağlantı havuzu ihtiyacını kaldırdı. Bir kayıt değişip tüm alanları eski haline dönerse aradaki geçmiş gözlenemez.

Servis sayfasında **Redis’e göz at** düğmesi ayrı bir pencere açar. DB numarası ve MATCH kalıbı **Tara** ile uygulanır. Başlıkta sonuçların ait olduğu DB görünür. **Taramaya devam et** boş ara sayfalarda da kullanılabilir. Bir anahtarı seçince ayrıntı okunur. TTL okuma anındaki milisaniye değeridir. Base64 seçeneği ham baytları gösterir.

Docker Exec tam container kimliğiyle çalışır. Yerel soket, doğrulanmış SSH veya TLS Docker ortamı desteklenir. [Okuma katmanı](../internal/explorer/redis_read.go) varsayılan kullanıcıyla redis-cli üzerinden [EVAL_RO](../internal/explorer/redis_read.lua) çalıştırır. Bu yöntemde port yayını veya yardımcı imaj gerekmez.

[Doğrudan bağlantı](../internal/explorer/redis_direct.go) go-redis ile TCP, TLS, özel CA, istemci sertifikası ve ACL kullanıcısını destekler. Cluster taraması seçilen birincil düğümü ve DB 0'ı kapsar. Sentinel adresi ve kimlik bilgileri ayrı girilir. Kullanıcı keşfedilen düğümü onaylar. Birincil sunucu değiştiğinde yazma başka sunucuda tekrarlanmaz. Yeniden bağlanmak gerekir. Kimlik bilgileri oturum sonunda bırakılır.

Liste en fazla 2.000 benzersiz anahtar veya 2 MiB Base64 anahtar metni tutar. String önizlemesi 64 KiB ile sınırlıdır. Koleksiyonlarda büyük yanıtlar reddedilir. Sayfalar farklı anlarda okunur. Sonuçlar canlı bir anlık görüntü garantisi vermez.

## İlk plan ve değerlendirilen alternatifler

Aşağıdaki bölümler geliştirme öncesindeki planı kaydeder. Güncel davranış yukarıdaki uygulanan tasarım bölümünde açıklanmıştır.

| Mevcut bileşen | Plan |
| --- | --- |
| [RedisInsight keşfi](../internal/plugins/redis.go) ve [datacc sağlayıcısı](../internal/explorer/datacc.go) | Compose bilgisi ile çalışan container bilgisini karşılaştır. Ortak keşif kurallarını testlerle çıkar. Tahmin edilen port veya image tek başına yazma yetkisi vermesin. |
| [Eklenti yöneticisi](../internal/plugins/plugins.go) | RedisInsight kurulumunu, elle eklenen bağlantıları ve kullanıcı tercihlerini koru. Yeni ekran RedisInsight'ı başlatmasın. |
| [Explorer yöneticisi](../internal/explorer/manager.go) | Servis sayfasında ayrı bir Rıhtım seçeneği sun. datacc ile PostgreSQL ve Redis'in birlikte açılmasını koru. |
| [Masaüstü bağlantıları](../cmd/rihtim-desktop/explorer.go) | Go tarafında ayrı Redis oturumları yönet. Wails üzerinden yalnızca sınırlandırılmış, tipli işlemler sun. |
| [Arayüz](../cmd/rihtim-desktop/frontend/) | Mevcut JS, tema ve çeviri düzenini kullan. Anahtar listesi ve değer ayrıntısı aynı ekranda olsun. |

Önerilen yeni Go paketi `internal/redis`, istemci adayı `go-redis/v9`. Sürüm seçmeden önce bağlantı kopması, otomatik tekrar, büyük yanıtlar ve iptal davranışı gerçek Redis ile doğrulanacak. Serbest komut çalıştırma, toplu silme, Cluster, Sentinel, Pub/Sub, Stream düzenleme ve bellek analizörü ilk sürümün dışında. Desteklenmeyen hedeflerde mevcut araçlar erişilebilir kalacak.

## Aşama 0 — Karşılaştırma ve örnek veri

- Ayrı bir test workspace'i kur. Aynı servis ve anahtar adlarını kullanan ikinci bir workspace oluştur. DB 0 ve DB 1'e birbirinden ayırt edilebilir değerler koy. Testler yalnızca kendilerinin oluşturduğu kaynakları temizlesin.
- Küçük ve büyük veri kümeleri üret. Boş, ikili, çok baytlı, süreli, çok büyük ve aynı görünen farklı anahtarları ekle. Beklenen ham baytları ve Redis komut sonuçlarını bağımsız bir test istemcisiyle kaydet.
- Mevcut RedisInsight sürümünde ilk ölçümleri [ölçüm protokolüyle](redis-review.md#performans) al. Önceki tahmini yüzdeleri kabul ölçütü olarak kullanma.

**Çıkış koşulu** Aynı veri kümesi tekrar kurulabiliyor ve ölçüm koşulları kayıtlı.

## Aşama 1 — Bağlantı ve oturum prototipi

1. Docker context, workspace kökü, servis, tam container kimliği, hedef port, DB ve kullanıcıyı Go tarafında tek oturuma bağla. Her oturuma benzersiz kimlik ver. Parolayı arayüze geri gönderme.
2. Önce yerel ve host'a yayınlanmış portu destekle. Port eşlemesini çalışan container üzerinden doğrula. Uzak context'te yerel bilgisayarın aynı portuna otomatik bağlanma.
3. Yayınlanmamış port için Docker ağı üzerinden geçici, hedefi sınırlı bir aktarım prototipi dene. Ek süreç veya yardımcı container gerekirse maliyetini ölç. Redis yapılandırmasını değiştirme, genel erişime port açma. Güvenilir bağlantı kurulamıyorsa nedenini göster ve mevcut Explorer seçeneğini sun.
4. DB değişince bağlantı havuzunu paylaşma. Eski istekleri iptal et, geç yanıtları oturum kimliğiyle ele. Workspace veya context değişiminde açık düzenleyiciyi geçersiz kıl. Başlamış yazmanın sonucunu eski hedefe bağlı kaydet.
5. ACL ve TLS gereken hedeflerde hataları açıkça göster. Kimlik doğrulama hatasında başka hesaba veya şifresiz bağlantıya otomatik geçme.

**Çıkış koşulu** İki workspace, iki DB, container yenileme ve bağlantı kopması senaryolarında hedefler karışmıyor. Desteklenen bağlantı türleri belgelenmiş.

## Aşama 2 — Salt okunur gezgin

- Başlıkta sürekli context, workspace, servis, DB ve bağlantı durumunu göster. İlk açılışta salt okunur çalış. Yenileme zamanı ile seçili DB sayacını sunucu geneli metriklerinden ayır.
- Anahtarları [SCAN](https://redis.io/docs/latest/commands/scan/) ile tara. Cursor'ı ondalık metin olarak taşı. Boş sayfada cursor sıfır olana kadar devam edebilme imkânı ver. Tekrarları ham anahtar üzerinden ayıkla. Filtre değişince taramayı sıfırla. Canlı taramayı tutarlı bir anlık görüntü gibi sunma.
- String için sınırlı önizleme, List ve ZSet için aralık, Hash ve Set için cursor kullan. Büyük tekil elemanların yanıt boyutunu da sınırla. Kesilmiş veya tutarsız sonuçları açıkça işaretle. Tür değiştiğinde eski ayrıntıyı temizle.
- Ham baytları Wails sınırında Base64 veya opak kimlikle taşı. JSON biçimlendirmesi yalnızca görünüm olsun. Geçersiz UTF-8, büyük sayılar, boş değerler ve özel karakterlerde kayıpsız ham görünüm sağla.
- [PTTL](https://redis.io/docs/latest/commands/pttl/) sonuçlarında süresiz, silinmiş ve süresi dolmak üzere olan anahtarı ayır. Ekran kapanınca arka plan isteklerini durdur.

**Çıkış koşulu** Bağımsız istemciyle karşılaştırmada sabit veri kümesinde eksik veya yanlış anahtar yok. Okuma işlemleri veri ve son kullanma zamanını değiştirmiyor. Büyük yanıtlar için sınır doğrulanmış.

## Aşama 3 — Sınırlı yazma

İlk kapsam yeni String oluşturma ve eksiksiz okunmuş küçük String'i düzenleme. Silme ve TTL değişikliklerini ayrı ayrı aç. Diğer türler salt okunur kalsın.

- Yeni anahtarda [SET NX](https://redis.io/docs/latest/commands/set/) kullan. Mevcut anahtarı düzenlerken atomik koşullu yazma uygula. Sunucu ve izinler gerekli garantileri sağlamıyorsa yazmayı kapat.
- Önerilen yöntem, kayıt sırasında aynı fiziksel bağlantıda [WATCH](https://redis.io/docs/latest/commands/watch/) ile başlayıp özgün ham değer, tür ve mutlak son kullanma zamanını tekrar kontrol etmek. Ardından tek değişikliği MULTI ve [EXEC](https://redis.io/docs/latest/commands/exec/) ile uygula. Çakışmada otomatik tekrar yapma. WATCH öncesinde değişip aynı duruma dönen bir kaydın geçmişini bu yöntem tespit edemez.
- Varsayılan düzenleme süreyi korusun. String için SET XX KEEPTTL kullan. Düzenleyicide geçen süreyi TTL'ye ekleme. TTL kaldırma, süre atama ve tekil silme için hedefi gösterip ayrı onay al.
- Go tarafı yazma anında hedefi ve oturumu yeniden doğrulasın. Kısmi önizlemeden kayıt, ham komut ve otomatik yazma tekrarını engelle. Yanıt koparsa sonucu belirsiz göster. Yeni bir okuma ile mevcut durumu göster, işlem geçmişi hakkında kesinlik iddia etme.

**Çıkış koşulu** [Risk listesindeki](redis-review.md) yazma engelleri kapanmış. İkinci istemciyle yarış ve ağ kesintisi testleri geçmiş.

## Aşama 4 — Kademeli yayın

1. Go birim ve Docker entegrasyon testlerini, Node arayüz testlerini, performans ölçümlerini ve mevcut Explorer ile eklenti regresyon testlerini çalıştır. [Repo test kurallarını](../CLAUDE.md) uygula.
2. Risk belgesine ölçüm, test adı, commit ve açık sınırlamaları işle. Önce salt okunur sürüm, sonra doğrulanan yazma işlemleri için ayrı karar ver.
3. Varsayılan araç seçimini gerçek sonuçlara göre değerlendir. Kullanıcının RedisInsight kurulumuna veya kayıtlı bağlantılarına otomatik müdahale etme. Geri dönüş için yeni seçeneği kapatıp mevcut araçları kullanabilmeyi doğrula.
