# Rıhtım Kafka inceleme ekranı — riskler ve kabul ölçütleri

Rıhtım bir Kafka'yı bu ekranda açar. Ekran varsayılan olarak salt okunurdur. Yönetim işlemleri her oturumda ayrıca açılır. İncelemeyi engelleyen tek bir hata, eksik sonuçların tam görünmesi veya başka bir cluster’a ait verinin gösterilmesi geçişi durdurur. Redpanda Console kaldırıldı, Kafka'lar bu ekranda açılır. AKHQ eklentisi ayrıdır ve durur.

## Deneme

Çalışan Kafka servisinin veya Docker konteynerinin ayrıntılarını açıp **Open Rıhtım Kafka** düğmesini seçin. Konular arasından bir topic ve partition seçin. İlk sorgu son 50 offset aralığından başlar. **Earliest** mevcut en eski offset’e gider. **Next page** son görülen kaydın bir sonraki offset’inden devam eder. **Go** kutusu 64 bit ondalık offset kabul eder. Kayıtların üstündeki cetvel, ekrandaki sayfanın partition içindeki yerini gösterir. Cetvelde bir yere tıklayınca oradan okunur. Mesajı genişletince key, header ve value alanları görülür. Base64 düğmesi ham değerleri incelemek içindir.

**Follow** son okunan konumdan devam eder. **Pause** sorguyu keser. Üstteki arama yalnızca ekrandaki kayıtları filtreler. **Search & export** altındaki **Scan all partitions** tüm partition’ları tarar. 500 eşleşme veya yaklaşık 12 MiB sınırında ya da bir partition okunamadığında taramanın eksik olduğunu açıkça yazar. **Consumer groups** bölümündeki lag, high watermark ile commit arasındaki offset farkıdır. Commit bulunmayan partition’lar listeye girmez. Lag hesaplanamayan partition nedeniyle birlikte gösterilir, sıfır sayılmaz.

Strimzi ve harici Kafka için **Tools → Service UI Images → Connect to a Kafka by its address…** yolunu kullanın. Strimzi listener’ının bootstrap adreslerini virgülle ayırarak girin. TLS için CA zorunludur. Docker’dan yalnızca bootstrap adresine erişilmesi yeterli değildir. Her broker’ın ilan ettiği adres de erişilebilir olmalıdır.

Panel gizlenince oturum açık kalır. Workspace değiştiğinde, sekme kapandığında ve uygulamadan çıkıldığında agent kaldırılır. Kapanma asenkrondur. Diğer araçlar mevcut davranışlarını korur.

## Doğrulanan kapsam

- Windows’ta Linux Docker engine ile Apache Kafka 3.9.1 KRaft, hem tek hem üç broker ile test edildi. Broker portları host’a açılmadı. Başsız Edge gerçek topic listesini yükledi. SASL/PLAIN için yanlış parolanın reddi ve doğru bilgilerle bağlantı doğrulandı. Bitnami Legacy Kafka 3.9 üzerinde KRaft ve SCRAM-SHA-512 ile kayıt okundu.
- Strimzi 0.45.0 Kafka 3.9.0 imajı Docker üzerinde KRaft modunda çalıştırıldı. Ayrı bir bootstrap adresi ve özel CA ile TLS üzerinden gerçek mesaj okundu. Bu test Kubernetes Operator, Ingress veya OpenShift Route kapsamıyor.
- Her iki topolojide de 1.000 mesaj 50’şer kayıtlık sayfalarla okundu. Her değer ve offset doğrulandı. İnceleme sonunda grup yoktu. Testin sonradan oluşturduğu ayrı grubun 750 commit ve 1.000 high watermark değerlerinden lag 250 hesaplandı. Üç broker testinde aktif lider yeniden başlatıldı ve aynı oturum üzerinden son kayıt okundu.
- Yük koşusunda bir topic için 100 partition listelendi. Ayrı bir topic’te 1.000.000 kayıt oluşturuldu ve son 50 kaydın her birinin değeri ve offset’i doğrulandı. Tüm milyon kayıt tek tek incelenmedi.
- Tek ve üç broker testlerinde sayfaların toplam okuma süreleri yaklaşık 269 ve 309 ms oldu. Son koşuda ilk 1.000 kayıt okunduktan sonra alınan iki Docker örneği sırasıyla 7,55 ve 7,26 MiB RAM, %0,02 ve %0 CPU gösterdi. Yalnızca agent ölçüldü. Bu değerler yoğun kullanımın tepe tüketimini, masaüstü maliyetini veya AKHQ farkını ölçmez.
- Transaction testinde iptal edilen kayıt gizlendi. 2,5 MB’lık zstd kaydı birebir okundu, 5 MiB’lık kayıt sınır hatası verdi ve compaction sonrası offset boşluğu geçildi.
- Üç broker testinde bir broker durdurulduğunda topic listesi açık kaldı, lidersiz partition işaretlendi ve aynı topic’in diğer partition’ları okundu. İlk sürümde tek bir lidersiz partition bütün ekranı kapatıyordu.
- Gerçek Schema Registry 7.9.0 ile değerler, key’ler, şema referansları ve parolalı giriş doğrulandı.
- Başsız Edge’de sayfalama, regex, tüm partition taraması, izleme ve canlı takip denendi. Yönetim formundan Türkçe karakterli kayıt gönderildi ve baytları ayrıca okunarak doğrulandı. Yanlış onay metniyle gönderme düğmesi kapalı kaldı.
- Topic oluşturma, ayar değiştirme, partition artırma, silme, ACL ekleme ve kaldırma, offset sıfırlama ve grup silme gerçek broker üzerinde HTTP ile denendi.
- Gerçek Strimzi Operator üzerinde mTLS ile okuma, geçici bir kind kümesinde geçti. Son kodla yeniden kurulan kümede tekrar geçti.
- Linux'ta gerçek Wails penceresinde (WebKitGTK) mesaj okuma, tüketici grupları, gizleyip geri açma, yanlış ve doğru giriş, bağlantı ayarları ve topic oluşturma denendi. Windows (WebView2) ve macOS pencerelerinde denenmedi.
- Redpanda 24.3 broker'ında bağlanma, okuma, yazma ve silme denendi.

## Risklerin durumu

22 Aralık 2026’da her maddenin kabul testi çalıştırıldı. ✅ denendi ve geçti. 🟡 bir kısmı bu ortamda denenemedi.

| Alan | Durum | Denenen | Açık kalan |
|---|---|---|---|
| Broker adresleri | 🟡 | Üç broker’dan biri kapalıyken okuma. Oturumun açıldığı broker kapanınca diğerleriyle devam etme. Strimzi NodePort. | Ingress, OpenShift Route, gerçek çoklu ağ. |
| Kimlik doğrulama | ✅ | ACL’li kullanıcı yalnızca izinli topic’i gördü, altı yazma işleminin altısı da reddedildi. Yanlış SAN ve başka CA açık bir sertifika hatasıyla durdu. Gerçek Operator ile mTLS okuması geçti. | Harici bağlantıda **TLS** seçilmezse iletişim düz metindir, bağlantı penceresi bunu yazar. Docker yöneticileri agent ortamındaki parolayı görebilir. Ayrı, salt okunur bir kullanıcı kullanın. |
| Okuma doğruluğu | ✅ | 135 kaydın offset, ham key, header ve değeri Kafka’nın kendi Java read_committed tüketicisiyle birebir aynı çıktı. İptal edilen işlemler, null, boş ve ikili değerler dahil. Ekranın kendisi de 264 kayıtla denetlendi: liste, metin, JSON, ağaç, Base64, JSON ve CSV çıktısı yazılanla aynı. Grup tablosu, Kafka 3.9.1 ve 4.1.0’da `kafka-consumer-groups.sh` ile aynı. Silinen aralık reddedildi. Açık transaction’ın beklettiği offset sayısı ekranda ⚠ ile gösteriliyor. | Görünür kayıt olmayan çok uzun bir aralık 12 saniyede okunamazsa hata verir, sessizce atlamaz. |
| Değişen veri | ✅ | Lider kapatılırken topic silinip aynı adla yeniden oluşturuldu. Eski imleç hiçbir yanıtta yeni topic’in kaydını göstermedi. | Sayfalar tek bir anlık görüntü değildir. Topic kimliği bildirmeyen broker'larda (Redpanda, 2.8 öncesi Kafka) silinip aynı adla açılan topic ayırt edilemez, ekran bunu ipucunda yazar. |
| Büyük veri | ✅ | 1.001 topic 38 ms’de listelendi. Açılmış hâli 40 MiB olan sıkıştırılmış batch’ler iki paralel sorguyla 24 kez okundu, örneklenen bellek en çok 158 MiB (sınır 256 MiB). Agent durdurulunca ekran hatayı ve **Oturumu yeniden aç** düğmesini gösterdi. | Çok daha büyük açılan bir batch agent’ı yine durdurabilir. |
| Yaşam döngüsü | ✅ | 30 oturum açılışın farklı anlarında kapatıldı, konteyner kalmadı. Zorla sonlandırılan uygulamanın agent’ı artık sahipsiz sayılıyor. | 0.37 ve öncesi Rıhtım'lar açılırken bu sürümün agent'larına dokunmaz (0.37.1'in temizliğiyle denendi). Docker’ın kendisi yeniden başlarsa oturum kapanır. |
| Paketleme | 🟡 | ARM64 agent derlendi ve emülasyonla açıldı. Explorer kodu Linux ve macOS için denetlendi. | macOS, Linux ve gerçek ARM64 bilgisayarda çevrimdışı kurulum. Agent, masaüstüyle aynı CPU mimarisi için paketlenir. |
| Arayüz | 🟡 | Başsız Edge’de 10 dakika canlı takipte yaklaşık 29.000 offset ilerlendi. Örneklenen ekranlarda boşluk yoktu, sayfa belleği 0,9 MiB’de sabit kaldı, agent 8 MiB’de bitirdi. Bağlantı penceresi ve çift tıklama koruması otomatik testlerle denendi. | Windows ve macOS penceresinde elle kullanım. Kafka’dan gelen hata metinleri İngilizcedir. |
| Yönetim | ✅ | Bütün işlemler gerçek broker’da denendi, yetkisiz kullanıcıda hiçbiri uygulanmadı. | Zaman aşımında işlemin uygulanıp uygulanmadığı bilinmez. Tekrarlamadan önce Kafka’yı kontrol edin. |
| Schema Registry | ✅ | Parolalı gerçek Registry 7.9.0 ile referanslı Avro, referanslı Protobuf ve şemalı key çözüldü. Yanlış parola ve bilinmeyen şemada hata ve ham değer birlikte gösterildi. Avro decimal, NaN ve sonsuz değerler birim testiyle denetlendi; şemada olmayan Protobuf alanı ve bozuk UTF-8 hata verir. | Özel CA'lı https registry gerçek Registry 7.9.0 ile denendi. JSON şemaya göre değil, yalnızca sözdizimi açısından denetlenir. 0 baytıyla başlayan ikili bir key şemalı sanılabilir. |
| Performans | ✅ | Üç dakika boyunca 528’er sorguda AKHQ ile karşılaştırıldı, iki tarafta da hata olmadı. 50 kayıtlık sayfanın ortancası 14 ms, AKHQ’da 35 ms. Örneklenen bellek 7,3–8,5 MiB, AKHQ’da 279–395 MiB. AKHQ’nun sayfası bir partition’dan okundu, iki sorgu birebir aynı iş değildir. | Masaüstü uygulamasının kendi tüketimi ölçülmedi. |

### Bu kontrolde bulunup düzeltilen hatalar

- Oturumun açıldığı broker kapanınca yeni okumalar başlayamıyordu.
- Monitor, kümeye dönen veya eklenen broker’ı göstermiyordu.
- Aynı namespace içindeki referanslı Avro şemaları gerçek Registry ile çözülemiyordu.
- Avro decimal ham bayt, NaN ise null görünüyordu; alan sırası her okumada değişiyordu.
- Protobuf’ta sıfır değerler ve iç içe bilinmeyen alanlar gösterilmiyordu.
- Hiç commit edilmemiş partition gecikme tablosunda yoktu. Yeni grup protokolünün üyeleri okunmuyordu.
- Başka gruba geçince ya da okuma başarısız olunca eski sayılar ekranda kalıyordu.
- Topic oluşturma, silme ve partition ekleme bittiği halde liste bir süre eski görünüyordu.
- Ağaç görünümü sayıyla metni ayırmıyor, iki kez yazılan alanın birini gizliyordu.
- Açık bir transaction’ın gizlediği kayıtlar ekranda belirtilmiyordu.
- Yeni açılan bir Rıhtım, çalışan başka bir Rıhtım’ın agent’larını siliyordu. Uzun canlı takip testinde agent’ın kaybolmasının nedeni buydu. Docker günlüğünde eski bir Rıhtım sürümünün açılıştaki temizlik isteği, agent’ın durdurulmasından 20 ms önce görünüyor.
- Konteyner oluşturulurken kapatılan oturum, arkasında başlamamış bir konteyner bırakabiliyordu.

## Tekrarlanabilir kontroller

Repo kökünde Go 1.26+, Node ve Docker ile çalıştırın. İlk komut yerel Linux imaj arşivini üretir. Agent değiştiğinde tekrar çalıştırın.

```sh
go run ./tools/kafkaimage
go test ./cmd/kafka-agent ./internal/explorer ./internal/docker ./cmd/rihtim-desktop
node --test 'cmd/rihtim-desktop/tests/*.test.cjs'
go test -tags e2e ./internal/explorer -run '^TestE2EKafkaAgent' -count=1 -v
go test -tags e2e ./cmd/kafka-agent -count=1 -v
go test -tags e2e ./internal/explorer -run '^TestE2EConcern' -count=1 -v
```

Gerçek Kafka testleri Apache, Bitnami Legacy, Strimzi ve Redpanda imajlarını kullanır. Ek koşular ortam değişkenleriyle açılır:

- `RIHTIM_KAFKA_LOAD=1`: 100 partition ve 1.000.000 kayıtlık yük testi
- `RIHTIM_KAFKA_EXTENDED=1`: Schema Registry ve yönetim işlemleri
- `RIHTIM_TEST_BROWSER=<Edge veya Chromium yolu>` ve `RIHTIM_KAFKA_BROWSER=1`: gerçek tarayıcı akışları
- `RIHTIM_KAFKA_SOAK=5m`: aynı broker üzerinde AKHQ karşılaştırması
- `RIHTIM_KAFKA_FOLLOW=10m`: canlı takip testinin süresi (tarayıcı yolu da gerekir)
- `RIHTIM_KAFKA_TLS_IMAGE=apache/kafka:3.9.1`: quay.io'ya erişim yoksa TLS testlerinin imajı
- `RIHTIM_KIND_LAB=1`: `scripts/perf/kafka-lab.yaml` ile kurulan geçici kind kümesinde mTLS testi

Test sonunda imajlar Docker önbelleğinde kalır. Kullanıcı workspace’lerine mesaj yazılmaz.
