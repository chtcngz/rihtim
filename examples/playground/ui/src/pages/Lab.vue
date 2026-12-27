<script setup>
import { onMounted, onUnmounted, ref } from "vue";
import { api } from "../api.js";

// name, title, what it does, where it shows in Rıhtım
const SCENARIOS = [
  ["slow-query", "Yavaş sorgu", "Milyonlarca satırlık tabloyu indekssiz tarar.", "Performans"],
  ["lock", "Kilit", "Bir ürün satırını kilitler, ikinci bağlantı onu bekler.", "Performans"],
  ["connections", "Boşta bağlantılar", "20 işlem açar ve açık bırakır.", "Performans"],
  ["errors", "Hata logları", "Java tarzı hata izleri yazar.", "lab servisinin logları"],
  ["log-burst", "Log yağmuru", "100.000 satır yazar; içinde IGNE-50000 saklı.", "Log araması"],
  ["cpu", "İşlemci", "Bir çekirdeği doldurur.", "lab servisinin kaynak kullanımı"],
  ["memory", "Bellek", "300 MB bellek alır, sonra bırakır.", "lab servisinin kaynak kullanımı"],
  ["crash", "Çökme", "Servis çöker, Docker yeniden başlatır.", "Yeniden başlama sayacı"],
];

const state = ref(null);
const perMinute = ref(30);
const error = ref("");
const said = ref("");
const brokenRow = ref(false);
const brokenImage = ref(false);
const bigImage = ref(false);
const many = ref(0);
let timer;

async function run(action) {
  try {
    error.value = "";
    await action();
  } catch (e) {
    error.value = e.message;
  }
}
async function look() {
  try {
    const first = !state.value;
    state.value = await api("/lab/state");
    if (first) perMinute.value = state.value.ordersPerMinute;
  } catch {
    state.value = null;
  }
}
onMounted(() => {
  look();
  timer = setInterval(look, 1500);
});
onUnmounted(() => clearInterval(timer));

const start = (name) => run(async () => {
  await api("/lab/scenarios/" + name, "POST");
  await look();
});
const setRate = () => run(async () => {
  await api("/lab/rate", "PUT", { ordersPerMinute: perMinute.value });
  await look();
});

// Faults of the page itself, for the Frontend tab: its errors and what makes it slow. They are not caught on purpose: they are for the browser's error list.
function throwError() {
  const basket = undefined;
  return basket.items.length;
}
const reject = () => {
  Promise.reject(new Error("Sepet kaydedilemedi"));
};
const failed = () => fetch("/api/lab/fail");
const missing = () => fetch("/api/orders/999999999");
const slow = async () => {
  said.value = "4 saniyelik istek gönderildi…";
  await fetch("/api/lab/slow?ms=4000");
  said.value = "Yavaş istek döndü.";
};
const repeat = async () => {
  for (let i = 0; i < 20; i++) await fetch("/api/catalog/products/1");
  said.value = "Aynı istek 20 kez atıldı.";
};
const perRow = async () => {
  await Promise.all(Array.from({ length: 12 }, (_, i) => fetch(`/api/catalog/products/${i + 1}`)));
  said.value = "12 ürün için 12 ayrı istek atıldı.";
};
const freeze = () => {
  const end = performance.now() + 3000;
  while (performance.now() < end);
  said.value = "Sayfa 3 saniye dondu.";
};
</script>

<template>
  <h1>Sorun üret</h1>
  <p v-if="error" class="error">{{ error }}</p>

  <section class="card">
    <h2>Veri hızı</h2>
    <p class="dim">Dakikadaki sipariş sayısı. Ödeme, kargo, Kafka, NATS ve Redis de buna göre dolar. 0 durdurur.</p>
    <form class="head" @submit.prevent="setRate">
      <input v-model.number="perMinute" type="range" min="0" max="600" step="10" />
      <input id="rate" v-model.number="perMinute" type="number" min="0" max="1200" />
      <button class="primary">Uygula</button>
      <span>Şu an: <b id="rate-now">{{ state ? state.ordersPerMinute : "?" }}</b></span>
    </form>
  </section>

  <h2>Sunucu tarafı</h2>
  <p class="dim">Her biri kendiliğinden biter ve mağazanın verisine dokunmaz.</p>
  <div class="cards">
    <div v-for="[name, title, what, where] in SCENARIOS" :key="name" class="card">
      <b>{{ title }}</b>
      <p>{{ what }}</p>
      <small>Bak: {{ where }}</small>
      <button :id="name" :disabled="!state || name in state.running" @click="start(name)">
        {{ state && name in state.running ? `Sürüyor, ${state.running[name]} sn` : "Başlat" }}
      </button>
    </div>
  </div>

  <h2>Tarayıcı tarafı</h2>
  <p class="dim">Sayfanın kendi hataları ve onu yavaşlatanlar. Bak: ui servisinin Arayüz sekmesi (izleme açıkken) ya da tarayıcının geliştirici araçları.</p>
  <div class="head">
    <button id="throw" @click="throwError">JavaScript hatası</button>
    <button @click="reject">Yakalanmamış Promise</button>
    <button @click="brokenRow = true">Çizim hatası</button>
    <button @click="failed">500 dönen istek</button>
    <button @click="missing">404 dönen istek</button>
    <button @click="slow">Yavaş istek</button>
    <button @click="repeat">20 kez aynı istek</button>
    <button @click="freeze">Sayfayı dondur</button>
    <button id="per-row" @click="perRow">Her satıra bir istek</button>
    <button id="many" @click="many = 60000">Binlerce öğe</button>
    <button @click="brokenImage = true">Eksik resim</button>
    <button id="big" @click="bigImage = true">Fazla büyük resim</button>
  </div>
  <p v-if="said">{{ said }}</p>
  <p v-if="brokenRow">{{ state.nothing.here }}</p>
  <img v-if="brokenImage" :src="'/yok.png'" alt="Eksik resim" />
  <!-- 2400 pixels wide, shown with 120 -->
  <img v-if="bigImage" src="/afis.jpg" alt="Fazla büyük resim" width="120" height="80" />
  <p v-if="many" class="many"><span v-for="n in many" :key="n">{{ n }} </span></p>
</template>
