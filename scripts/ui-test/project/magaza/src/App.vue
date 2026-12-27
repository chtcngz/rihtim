<script setup>
import { onMounted, ref } from "vue";
import Siparisler from "./Siparisler.vue";
import { ekle, ode, sepet } from "./sepet.js";

const kok = import.meta.env.BASE_URL;
const urunler = ref([]), acik = ref(false);
onMounted(async () => { urunler.value = await (await fetch(kok + "urunler.json")).json(); });
</script>

<template>
  <h1>Mağaza</h1>
  <ul>
    <li v-for="u in urunler" :key="u.no">
      <!-- fault: semaver.svg was never added -->
      <img :src="kok + u.resim" :alt="u.ad" width="48" height="48" />
      {{ u.ad }} <button :data-ekle="u.no" @click="ekle(u)">Sepete ekle</button>
    </li>
  </ul>
  <p>Sepet: {{ sepet.length }}</p>
  <button id="ode" @click="ode">Öde</button>
  <button id="siparisler" @click="acik = !acik">Siparişlerim</button>
  <Siparisler v-if="acik" />
</template>
