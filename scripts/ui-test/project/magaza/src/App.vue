<script setup>
import { onMounted, ref } from "vue";
import Kampanya from "./Kampanya.vue";
import Siparisler from "./Siparisler.vue";
import Stok from "./Stok.vue";
import { ekle, ode, sepet } from "./sepet.js";

const kok = import.meta.env.BASE_URL;
const urunler = ref([]), acik = ref(false), stok = ref(false), kampanya = ref(false);
// An address of the page's own; fault: the server does not know it when it is reloaded
const hakkinda = () => history.pushState({}, "", import.meta.env.BASE_URL + "hakkinda");
onMounted(async () => { urunler.value = await (await fetch(kok + "urunler.json")).json(); });
</script>

<template>
  <Kampanya v-if="kampanya" />
  <h1>Mağaza</h1>
  <ul>
    <li v-for="u in urunler" :key="u.no">
      <!-- fault: semaver.svg was never added -->
      <img :src="kok + u.resim" :alt="u.ad" width="48" height="48" />
      {{ u.ad }} <button :data-ekle="u.no" @click="ekle(u)">Sepete ekle</button> <Stok v-if="stok" :no="u.no" />
    </li>
  </ul>
  <p>Sepet: {{ sepet.length }}</p>
  <button id="ode" @click="ode">Öde</button>
  <button id="siparisler" @click="acik = !acik">Siparişlerim</button>
  <button id="stok" @click="stok = !stok">Stoklar</button>
  <button id="hakkinda" @click="hakkinda">Hakkında</button>
  <button id="kampanya" @click="kampanya = !kampanya">Kampanya</button>
  <Siparisler v-if="acik" />
  <Kampanya v-if="kampanya" />
</template>
