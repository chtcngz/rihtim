# NATS Studio geliştirme sonu değerlendirmesi

Veri doğruluğu sürüm koşuludur. Aşağıdaki kutular yalnızca test adı, sunucu ve istemci sürümü, gözlenen sonuç ve varsa ölçüm kaydedildikten sonra işaretlenir. Desteklenmeyen özellik kapalı kalır. Yanlış hedef, yanlış değer, sessiz kayıp veya doğrulanamayan bir işlemin başarılı gösterilmesi sürümü engeller.

## Projeye alınırken yapılanlar · 23 Aralık 2026

Linux üzerinde NATS 2.11, 2.12 ve 2.15.4 ile çalıştırıldı. Aşağıdaki 22 Aralık değerlendirmesi katkıcının özgün kaydıdır.

| Konu | Önce | Şimdi | Test |
| --- | --- | --- | --- |
| Silme anında gelen mesaj | Sunucunun kabul ettiği mesaj stream ile birlikte silinebiliyordu | Stream önce yazanlara kapatılır, durum yeniden karşılaştırılır, fark varsa yapılandırma geri konur | `TestDeleteLosesNoConfirmedMessage`, `TestHoldAndReopen`, `TestCluster` |
| Silme yarıda kalırsa | — | Bağlantı kopsa, panel ya da uygulama kapansa da yapılandırma geri konur. Konamazsa panel bunu söyler | `TestInterruptedDeletionIsUndone`, `TestHoldThatCannotBeUndone` |
| Çok konulu stream | 1 milyon konuda her liste yazanları yaklaşık 0,5 saniye bekletiyordu | 200.000 konunun üstünde tam liste istenmez | `TestCrowdedStreamIsSpared` |
| Büyük stream yedeği | Sunucu bütün stream’i okuduktan sonra sınır aşılıyordu | 256 MiB üstü baştan reddedilir | `TestSnapshotOfLargeStreamIsNotStarted` |
| Kararsız testler | Sunucu hazır olmadan bağlanılıyordu | Sunucunun selamı beklenir | `awaitServer` |
| Leaf node arkasında hesap | Karşı taraftaki sunucu önce yanıtlarsa hesap “Bilinmiyor” kalıyor, yazma ara ara kapanıyordu | Bağlı sunucunun yanıtı beklenir | `TestAccountFromTheConnectedServer`, `TestSameNameInTwoDomains` |
| Sızıntı | Elle ölçülüyordu | Her test koşusunda goroutine ve bellek denetlenir | `TestNothingIsLeftBehind` |
| Uzak Docker context | Yalnızca kodda görülmüştü | Port önerilmediği test edilir | `TestNATSCandidatesOnlyOfThisComputer` |

Gerçek uygulama arka tarafı ve görünür Chromium penceresiyle ölçüm (Linux): 200 aç/kapat sonrasında Go süreci 198 → 199 MB, arayüz belleği 4,1 → 4,1 MB, DOM düğümü 850 → 850. 160 kez 1 MB’lık mesaj okumada Go süreci 238 → 227 MB. Yoğun trafikte beş canlı örnek alındı. 50 ms’yi aşan arayüz donması ölçülmedi.

**Hâlâ denenmedi:** Windows (WebView2) penceresinde aynı ölçüm, yerel dosya kaydetme ve açma pencereleri.

**Kalan risk:** Rıhtım, silmenin birkaç milisaniyelik kapatma anında zorla sonlandırılırsa stream `_RIHTIM_HOLD.…` konusuyla kalabilir. Mirror ve source ile beslenen stream’lerde kaynaktan gelen kayıtlar kapatılamaz; özgün kayıtlar kaynakta durur.

## Sonuç · 22 Aralık 2026

19 maddenin 16’sı kanıtla kapandı, 3’ü açık. **Bu haliyle sürüme hazır değildir.** Değerlendirme sırasında yedi ürün hatası bulundu ve testleriyle düzeltildi. En önemlisi, değişen bir sunucuda eksik stream listesinin tamam olarak gösterilmesiydi.

Testler Windows üzerinde Go 1.27.5 ve nats.go 1.56.0 ile, NATS 2.11, 2.12 ve 2.15.4’e karşı çalıştırıldı. `TestRetire*` ve `TestLaggingReplica` yalnızca 2.15.4 kullanır.

## Uygulama sırası

1. Rıhtım içine gömülü Go istemcisi ve Wails paneli. Manuel bağlantı, sunucu kimliği ve salt okunur JetStream envanteri.
2. Workspace keşfi, kimlik profilleri, TLS ve yetkiye göre sunucu, hesap, bağlantılar, abonelikler, route, gateway, leaf node ve cluster görünümü.
3. Stream ve consumer ayrıntıları, mesaj tarama, KV geçmişi, Object Store, filtreli Core canlı izleme ve advisory olayları.
4. Ayrı yazma yetkisiyle publish, request/reply, stream ve consumer yönetimi, KV ve nesne işlemleri. Silme, purge, replay, restore ve cluster yönetimi ayrı risk incelemesinden geçer.
5. Sürüm ve yetki matrisi, hata enjeksiyonu, yük testi ve aşağıdaki maddelerin kanıtlarla değerlendirilmesi.

## Veri doğruluğu ve izolasyon

- [x] Her sonuç bağlantı, hesap kapsamı, JetStream domain, sunucu kimliği ve ölçüm zamanıyla ilişkilendiriliyor. Bilinmeyen kimlik açıkça belirtiliyor. Aynı isimli iki stream farklı hesaplarda ve domainlerde test edildi.
  - Kanıt: `TestTLSAccounts`, `TestSameNameInTwoDomains`. Aynı adlı stream iki hesapta ve HUB ile LEAF domain’lerinde ayrı kaldı. Hesap bulunamazsa panel “Bilinmiyor” gösterir ve yazmayı kapatır.
- [x] Workspace, Docker context, profil değişimi ve pencere kapanışında eski istekler iptal ediliyor veya geç sonuçlar atılıyor. A → B → A geçişinde eski yanıt yeni ekrana yazılamıyor.
  - Kanıt: `TestDisconnectDuringRead`, `nats-ui.test.cjs`. A → B → A geçişinde ilk A’nın geç yanıtı atıldı, geç açılan bağlantı kapatıldı. Workspace, context ve pencere kapanışındaki `Close` çağrıları kod okunarak doğrulandı.
- [x] JetStream kapalı, yetki yok, timeout, erişilemiyor, veri eksik ve gerçekten boş durumları ayrılıyor. Bir sayfa başarısızsa eksiksiz liste ya da sıfır gösterilmiyor. Eski veri canlı gibi görünmüyor.
  - Kanıt: `TestDisabledJetStream`, `TestCoreOnly`, `TestPages`, `TestInventory`, `nats.test.cjs`. Oturumda kapalı JetStream önceden genel API hatası olarak görünüyordu, düzeltildi.
- [x] Sunucu başına izleme sonuçları cluster toplamı olarak sunulmuyor. Replikalar çift sayılmıyor. Lider değişimi, geciken replika ve ağ kopması sırasında tutarsız okumalar işaretleniyor. Çoklu istekler atomik snapshot sayılmıyor.
  - Kanıt: `TestCluster`, `TestLaggingReplica`, `TestRetireWithSingleReplica`. Donan replika geride göründü, erişilemeyen stream varken liste eksik sayıldı. Panel, yanıtın bağlı düğüme ait olduğunu ve okumaların farklı zamanlara yayıldığını yazar.
- [x] Sayfalama sırasında ekleme ve silme, tekrar, limit, iptal ve eksik yanıt test edildi. Kesin bütünlük kanıtlanamıyorsa kapsam belirtiliyor. Sequence aralığı mesaj sayısı değildir. Silme, expiry, rollup ve purge sonrası boşluklar korunuyor.
  - Kanıt: `TestInventoryDuringChanges`, `TestPageSwap`, `TestGapsAfterExpiryAndPurge`, `TestHighTraffic`. **Hata bulundu ve düzeltildi.** Eşzamanlı ekleme ve silmede 600 stream’in 599’u tamam olarak gösteriliyordu. Çok sayfalı liste artık tek yanıtlık `STREAM.NAMES` ile karşılaştırılıyor.
- [x] uint64 sequence, revision, sayaç ve nanosaniyeler Go → Wails → JS boyunca tam korunuyor. 2^53 sınırı ve uint64 üst sınırı test edildi. UTC zamanı, yerel gösterim ve sunucu ile istemci saat farkı ayrılıyor.
  - Kanıt: `TestInventory`, `TestTextIsVerbatim`, `TestUnknownConfigKept`, `nats.test.cjs`, `nats-ui.test.cjs`. Okuma zamanı artık “bu bilgisayarın saati” olarak etiketli. Sunucu zamanları yanıtın içinde ham durur.
- [x] Pending, ack pending, redelivery, delivered, ack floor, consumer sequence ve stream sequence ayrı gösteriliyor. Stream mesajları ile consumer bekleyenleri birbirinden türetilmiyor.
  - Kanıt: `TestDockerInventory/studio` Interest denemesi. Consumer yanıtı sunucudan geldiği alanlarla gösterilir, hiçbir değer hesaplanmaz.
- [x] Ham payload, tekrarlı header, binary, geçersiz UTF-8 ve büyük JSON sayıları kayıpsız. Formatlama yalnızca önizleme. Kırpılan veri açıkça belirtiliyor. Dışa aktarma byte düzeyinde karşılaştırıldı.
  - Kanıt: `TestTextIsVerbatim`, `TestReadableKeepsMeaning`, `TestDockerInventory/studio`, `TestNATSSaveNew`. `<`, `>` ve `&` artık kaçışsız gösterilir. 65.536 karakteri aşan metin açık bir notla kısaltılır, kaydetme tam veriyi kullanır. Kaydetme penceresinin kendisi elle denenmedi.

## Gözlem ve yönetim yan etkileri

- [x] Salt okunur tarama mevcut consumer üzerinden fetch, ack, nak, term, replay veya consumer oluşturma yapmıyor. WorkQueue ve Interest retention testlerinde mesajlar, consumer listesi ve ack durumu değişmedi.
  - Kanıt: `TestDockerInventory/studio`, üç sürümde.
- [x] Core canlı akışı geçmiş veya eksiksiz kayıt gibi gösterilmiyor. Varsayılan geniş abonelik ve queue group yok. Observer aboneliğinin request/reply no-responders davranışını etkileyebileceği kullanıcıya bildiriliyor. Kopma, slow consumer ve yerel düşürmeler ayrı gösteriliyor. Bilinmeyen kayıp sıfır değil.
  - Kanıt: `TestDroppedSample` 500 mesajın 372’sini düşürttü, sayaç 372 ve slow consumer gösterdi. Her örnek `complete_history: false` taşır. Kopma, oturum kapandı olarak bildirilir.
- [x] Core publish, JetStream PubAck ve uygulama yanıtı ayrılıyor. Timeout sonrası sonuç belirsiz. Kör tekrar yok. Mesaj kimliği ve deduplication penceresi sınırları test edildi.
  - Kanıt: `TestLostConfirmation`, `TestHighTraffic`, `TestDockerInventory/studio`. Yanıt gelmeyince sonuç belirsiz bildirildi. Dedup penceresi ve aynı kimlikle farklı içerik sınandı.
- [x] Yazmadan önce hedef, yetki ve güncel konfigürasyon yeniden kontrol ediliyor. KV için revision, desteklenen publish işlemleri için beklenen sequence kullanılıyor. Atomik koşul yoksa yarış riski gösteriliyor. Bilinmeyen config alanları düşürülmüyor.
  - Kanıt: `TestKeyRace`, `TestGuardRaces`, `TestUnknownConfigKept`. Araya giren istemcinin KV değeri korundu. Yetkiyi sunucu uygular, oturum yalnızca hesabı doğrular. Onay metni yarış riskini yazar.
- [x] Silme, purge, retention daraltma, consumer reset ve restore için etki önizlemesi, hedefi yazarak onay, gerektiğinde doğrulanmış yedek ve işlem sonrası sunucudan doğrulama var. İşlem günlüğünde sır veya içerik yok.
  - Kanıt: `TestGuardRaces`, `TestChallengeNamesTarget`, `TestRetireWithSingleReplica`, `TestDockerInventory/studio`. **Eksik bulundu ve düzeltildi.** Onay kodunda KV anahtarı, nesne adı ve mesaj sırası yoktu. KV ve nesne silmede yedek istenmez, bu bir ürün kararıdır. Audit kaydına yalnızca işlem adı ve durum yazılır, bu kod okunarak doğrulandı.
- [x] KV silme işareti, purge ve geçmiş ayrılıyor. Object Store indirmesinde boyut ve digest doğrulanıyor. Eksik nesne başarılı görünmüyor.
  - Kanıt: `TestDeletionMarkersAndHistory`, `TestDamagedObject`. PUT, DEL ve PURGE artık açıkça yazılır. Parçası eksik veya baytları değişmiş nesne reddedildi.

## Güvenlik ve kaynak tüketimi

- [x] Varsayılan salt okunur. Yetki sunucuda da sınırlandırılmış. TLS kimlik doğrulaması atlanmıyor. Token, parola, seed, creds, sertifika anahtarı ve payload log, hata, ayar, audit veya export içine sızmıyor. Sunucu kaynaklı metin HTML olarak yorumlanmıyor.
  - Kanıt: `TestSecretsAndLeftovers` dokuz izleme yanıtında, oturumlarda ve hatalarda parola aradı, bulmadı. `TestTLSAccounts`, `TestClientCertificate`, `TestCredentialsFile`, `nats-ui.test.cjs`. Kayıtlı profil sır ve yazma izni içermez. Snapshot arşivi mesaj içeriğini bilerek ve şifresiz taşır.
- [ ] Monitoring portu otomatik yayınlanmıyor. Sistem hesabı ve uygulama hesabı ayrılıyor. Uzak Docker hostu, yayınlanmamış port, NAT ve TLS hostname uyuşmazlığı yanlış hedefe sessiz geçiş yapmıyor.
  - Kanıt: `TestTLSAccounts` başka hosta ait sertifikayı reddetti, `TestNATSCandidates` yalnızca yayınlanmış yerel portları önerdi. **Açık:** uzak Docker context ile öneri verilmediği yalnızca kodda görüldü, gerçek bir uzak hostla denenmedi.
- [ ] Panel kapalıyken ek polling, kalıcı abonelik ve yardımcı konteyner yok. İstek süresi, eşzamanlılık, yanıt boyutu, liste ve canlı akış tamponları sınırlı. Büyük payload ve yüksek hızda UI kilitlenmiyor.
  - Kanıt: `TestSecretsAndLeftovers` 100 oturum sonrasında sunucuda bağlantı ve abonelik artışı görmedi. Sınırlar kodda sabittir. **Hata bulundu.** 1 MiB mesajı ekrana yerleştirmek yaklaşık 1 saniye sürüyordu. Görünen metin 65.536 karakterle sınırlandı ve bu testten geçti. Yeniden ölçümde yerleşim en çok 23 ms sürdü. Kullanıcı “Tümünü göster” derse donma yine yaşanır. **Açık:** gizli pencere boyama yapmaz. Görünür pencerede yüksek trafik ve büyük mesaj denenmeli.
- [ ] Boşta, açık panel, yüksek trafik, büyük envanter ve 100 aç/kapat döngüsünde CPU, RSS, goroutine, socket, sunucu yükü ve UI gecikmesi öncesi/sonrası ölçüldü. Sızıntı ve sınırsız büyüme yok.
  - Kanıt: Gerçek pencere ölçümleri ve `TestSecretsAndLeftovers` sunucu belleği. 2.15.4 üzerinde 17,4 MB → 20,4 MB. **Hata bulundu ve düzeltildi.** 1 MiB’lik mesaj 120 kez okununca toplam RSS 606 MB’tan 1.397 MB’a çıkıyor, panelden çıktıktan 25 saniye sonra 1.214 MB’ta kalıyordu. Büyük yanıtlar artık Go’da tutuluyor (`TestLargeAnswerStaysInGo`). Aynı denemede 564 MB’tan 638 MB’a çıktı ve 25 saniye sonra 521 MB’a indi. “Tümünü göster” tam metni yine arayüze taşır. **Açık:** Ölçümler yüklü makinede ve gizli pencerede alındı. Arayüz yenilendikten sonra aynı koşu tekrarlandı. RSS 487 MB → 701 MB, panelden çıktıktan 25 saniye sonra 525 MB. Mesaj artık hem okunur hem ham biçimde gösterildiği için tepe değer önceki düzeltmeden (638 MB) yüksek, büyüme sınırlı.
- [x] Gerçek tek düğüm ve üç düğümlü cluster üzerinde sabit veri setiyle NATS CLI ve doğrudan API sonuçları karşılaştırıldı. JetStream kapalı, kısıtlı yetki, TLS, gecikme, kopma ve lider değişimi denendi. Go, frontend, race ve performans test sonuçları kaydedildi.
  - Kanıt: `TestHighTraffic` ve `TestCluster` NATS CLI v0.5.2 ile 2.11, 2.12 ve 2.15.4 üzerinde eşleşti. Race testi, 2.15.4 `nats-server` ile tek sunuculu senaryolarda temiz geçti. Küme senaryoları race altında çalıştırılmadı.

## İlk aşama test kaydı

Windows üzerinde Go 1.27.5, nats.go 1.56.0 ve tek düğümlü `nats:2.11-alpine` kullanıldı. Bunlar ara sonuçlardır. Yukarıdaki sürüm kontrolleri açık kalır.

- `TestInventory` ve `TestPages` büyük sequence değerlerini, hatalı cevapları, eksik ve yinelenen sayfaları, değişen toplamı ve zaman aşımını sınadı.
- `TestDockerInventory` boş sunucuyu ve tek mesajlı WorkQueue stream’ini okudu. Ayrı bir istemciyle okuma sonrasında bir mesaj ve sıfır consumer doğrulandı.
- 260 boş stream eklendikten sonra 261 stream için 100 ardışık okuma ortalama 16,64 ms sürdü. Her turda bağlantı yeniden kuruldu. Bu ölçüm UI, CPU veya RSS sonuçlarını kapsamaz.
- `cmd/rihtim-desktop/tests/nats.test.cjs` büyük sayı gösterimini, HTML kaçışını, hata ve boş liste ayrımını, yinelenen gönderimi ve kapatılan görünümün geç yanıtını sınadı.

Yük denemesini yerel Docker üzerinde tekrarlamak için PowerShell komutları

```powershell
$env:RIHTIM_TEST_NATS = "1"
$env:RIHTIM_NATS_LOAD = "1"
go test -count=1 -v ./internal/natsstudio
```

## Genişletilmiş panelin doğrulama kaydı

Windows üzerinde Go 1.27.5 ve nats.go 1.56.0 ile NATS Server 2.11.17 ve 2.12.15 kullanıldı. İkinci sürümü sınamak için yukarıdaki komutlarda `RIHTIM_TEST_NATS` değerini `2.12` yapın. Bir satırın geçmesi, aynı konudaki bütün sürüm koşullarını tek başına karşılamaz.

| Deneme | Gözlenen sonuç |
| --- | --- |
| `TestCluster` | Üç düğümlü gerçek cluster üzerinde üç replikalı bir stream oluşturuldu. Lider değişti, iki replika güncel duruma geldi ve envanter tek mesaj gösterdi. |
| `TestTLSAccounts` | Güvenilmeyen sertifika reddedildi. Yerel CA ile iki hesapta aynı isimli stream birbirinden ayrı kaldı. LOCAL domain’i okundu. OTHER seçildiğinde varsayılan domain’e geçilmedi. Sistem hesabı dokuz izleme sorgusunu yanıtladı. Kısıtlanmış kullanıcıda yetki hatası alındı. |
| `TestDockerInventory/studio` salt okunur tarama | WorkQueue üzerindeki mesaj korundu ve consumer oluşmadı. Interest üzerinde ayrı bir istemciyle karşılaştırılan pending 1, ack pending 0 ve delivered stream sequence 0 kaldı. Ack floor değişmedi. Geçersiz UTF-8 baytları ve tekrarlı iki Trace başlığı korundu. |
| `TestDisconnectDuringRead` | Yanıtı geciken istemciye ikinci işlem kabul edilmedi. Bağlantı kapatılınca okuma iptal edildi. Hesap tespit edilemediğinde yazma kapalı kaldı. |
| `TestDockerInventory/studio` | Core request/reply, JetStream PubAck, tek mesaj replay, stream ve consumer işlemleri, pause/resume, silme, purge, KV geçmişi ve revizyon, dosya içeriği ve canlı örnekleme denendi. Önizleme sonrası veri değiştiğinde silme reddedildi. |
| Snapshot turu | Yeni dosyaya alınan stream silinip aynı adla geri yüklendi. Özgün mesaj okundu. Tekrar kullanılan onay ve değiştirilen dosya reddedildi. |
| `nats-ui.test.cjs` | Edge headless içinde gerçek panel betikleri, taklit Wails köprüsüyle çalıştırıldı. Sekmeler, işlem listesi, okunur kayıtlar, eskiyen yanıt, süresi dolan plan, doğru akışa giden kısayol, hassas sayı, güvenli metin, önizleme ve bağlantı kapatma denendi. |
| `differential_test.go` | Rastgele 160 kayıt panelden ve ayrı istemciden okunup bayt bayt karşılaştırıldı. Satır sonu, boşluk ve emoji içeren nesne adları denendi. |
| `torture_test.go` | Yedek, silme ve geri yükleme sonrası yaklaşık 350 kayıt, başlıklar ve üç tüketici konumu aynı. NATS 2.15 yalnızca oluşturulma zamanını yeniliyor, resmî araç da aynı sonucu veriyor. Yaklaşık 200 bozuk arşiv reddedildi. 120 rastgele KV değişikliği ve eşzamanlı yazma sırasında 150 purge denendi. |
| `nats-desktop.ps1` | Gerçek pencereden beş yazma ve silme yapıldı, sonuç ayrı istemciyle doğrulandı. |
| Go race | Linux Go 1.26 konteynerinde birim ve oturum iptal testleri geçti. İçeride Docker çalışmadığı için sunuculu testler ayrı Windows koşusunda yapıldı. |

### Kaynak tüketimi

`measureStudio` aynı test sürecinde 261 stream ile çalıştı. Her seferinde yeniden bağlanan 100 okuma ortalama 15,94 ms, açık oturumdaki 100 okuma ortalama 7,66 ms sürdü. Açık oturumdaki okumalar toplam 0,234 CPU saniyesi kullandı. Bir saniyelik boşta örneğinde ölçülebilir CPU farkı çıkmadı.

100 yeniden bağlantı sonrasında goroutine sayısı 10 → 10, RSS 18.784.256 → 18.964.480 bayt ve Go heap 753.240 → 778.168 bayt ölçüldü. Bu değerler istemci test sürecine aittir. WebView2 veya NATS sunucusunun yükünü kapsamaz.

### Yönetim korumaları

22 Aralık 2026. Windows, Docker üzerinde tek kullanımlık sunucular.

| Deneme | Gözlenen sonuç |
| --- | --- |
| `TestGuardRaces` | İkinci istemci yedek, önizleme ve onay arasında araya girdi. İlerleyen consumer, değişen ayar, yeniden oluşturulan stream ve bozulan arşivde işlem reddedildi, stream yerinde kaldı. Bu test eklenmeden önce consumer ilerlemesi fark edilmiyor ve stream siliniyordu. |
| `TestSnapshotUnverified` | Snapshot sırasında yazılan stream için işlem hata verdi ve doğrulanamayan dosya bırakılmadı. |
| `TestLostConfirmation` | Mesajı alıp yanıt vermeyen sunucuda bağlantı kapandı. Sonuç belirsiz olarak bildirildi. |
| `TestTokenLogin` | Yanlış token reddedildi, doğru token ile envanter okundu. |
| `TestRetireOfflinePeer` | 2.15.4 ile dört düğümlü kümede etkin üye reddedildi, düzgün durdurulan üye çıkarıldı. |
| `TestRetireWithSingleReplica` | 2.15.4. Üye çevrimdışıyken envanter eksik olarak bildirildi. Çıkarma sonrasında üç replikalı stream’in mesajı korundu, tek replikalı stream sunucu tarafından boş olarak yeniden kuruldu. Yerleşimi o üyeye bağlı stream kayıp kaldı ve envanter tamam olarak gösterilmedi. |
| `TestLaggingReplica` | 2.15.4. Dondurulan replika güncel değil ve 500 kayıt geride göründü. Envanter 500 mesajı doğru gösterdi. Replika açılınca yetişti. |
| `TestClientCertificate` | Tanınan istemci sertifikası kabul edildi. Yabancı sertifika ve sertifikasız giriş reddedildi. |
| `TestCredentialsFile` | Operatör modunda `.creds` ile hesap doğrulandı. Yanlış anahtar ve eksik dosya reddedildi. |

### Gerçek Wails penceresi

`scripts/perf/nats-desktop.ps1`, gizli pencere, 261 stream, NATS 2.11. Go ve WebView2 süreçlerinin toplamıdır, uygulamanın kendisini de kapsar. RSS paylaşılan sayfaları birden fazla sayabilir. Aşağıdaki koşu bu bölümdeki koruma düzeltmelerinden önce alındı.

| Ölçüm | Sonuç |
| --- | --- |
| 100 okuma, 50 satırlık sayfa | p50 10,9 ms, p95 16,6 ms. Sayfalamadan önce 22,6 ms ve 29,2 ms. |
| Toplam RSS | Panel açılmadan 439 MB, 100 yeniden bağlantı sonunda 527 MB, 226 saniyelik okuma sonunda 506 MB, bitişte 527 MB. |
| Go süreci RSS | Panel açılmadan 42,4 MB, bitişte 45,2 MB. |
| Goroutine | Panel açılmadan 54, bitişte 43. |
| 10.000 × 4 KiB Core trafik | 0,86 saniyede yayınlandı. Örnek 50 mesaj sınırında durdu. |

Koruma düzeltmelerinden sonraki kısa koşularda KV ve nesne dizininden tıklayarak okuma ile subject filtresi gerçek pencerede geçti. Canlı örnekteki 50 mesajın her biri 4.096 bayt olarak eksiksiz geldi, düşürme sayacı 0 gösterdi. Go süreci bazı açılışlarda 40 MB, bazılarında 84 MB ile başladı. Eski ve yeni derleme aynı koşullarda ikişer kez açıldı. Eski derleme iki kez 84 MB, yeni derleme bir kez 40 MB ve bir kez 84 MB ölçüldü. Fark panel açılmadan önce oluşuyor ve bu kaynak değişikliğinden gelmiyor.

### Açık sınırlar

- Çok sayfalı envanterde stream adları son bir tek okumayla karşılaştırılır. Sayılar yine farklı anlara ait olabilir. Sürekli stream eklenip silinen sunucuda liste çoğu zaman eksik olarak bildirilir. Consumer, subject ve anahtar sayfalarında bu karşılaştırma yoktur. Consumer, anahtar ve nesne dizinleri sayfa sayfa okunur. Anahtar ve nesne sayfası en çok 1.000 kayıttır (`TestIndexPages`). Canlı örnekleme eksiksiz geçmiş sağlamaz.
- Stream açıklaması, saklama limitleri ve belirli consumer alanları düzenlenebilir. Yerinde consumer reset yalnızca NATS 2.15 ve üzerinde açıktır.
- Yedek makbuzu yalnızca o oturumdaki son snapshot için geçerlidir. Stream silmede bütün consumer konumları, consumer silme ve reset işlemlerinde hedef consumer karşılaştırılır. Limit, purge ve mesaj silmede consumer konumu karşılaştırılmaz. KV ve nesne silmede yedek şartı yoktur.
- Çevrimdışı üyede tek replika duran stream ve consumer’lar sistem hesabından görülemez. NATS 2.15.4 üye çıkarıldıktan sonra böyle bir stream’i aynı ad ve oluşturma zamanıyla boş olarak yeniden kurar. Envanter bunu sağlıklı boş stream olarak gösterir. Yerleşim kuralı başka üyeye izin vermiyorsa stream kayıp kalır ve envanter eksik olarak bildirilir. Önizleme bunu bildirir, kontrol kullanıcıya kalır.
- İkinci okumayla yapılan hedef kontrolü atomik değildir. Object Store değişiklikleri ve silme işlemleri sırasında bağımsız yazıcılar varsa yarış riski sürer.
- Envanter 1.024 stream, 32 sayfa ve sayfa başına 4 MiB ile sınırlıdır. Dosya yükleme ve nesne okuma sınırı 1 MiB, snapshot sınırı 64 MiB’dir. Arşiv şifrelenmez. Yalnızca güvenilen dosyalar geri yüklenmelidir.
- Yerel dosya kaydetme ve açma diyalogları gerçek pencerede elle doğrulanmadı.

## Referanslar

[Go JetStream API](https://pkg.go.dev/github.com/nats-io/nats.go/jetstream) · [Core NATS](https://docs.nats.io/learn/core-nats/publish-subscribe) · [Request/reply](https://docs.nats.io/concepts/request-reply) · [Monitoring](https://docs.nats.io/learn/monitoring/monitoring-endpoints) · [KV](https://docs.nats.io/learn/key-value/)
