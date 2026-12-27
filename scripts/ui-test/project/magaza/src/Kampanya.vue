<script setup>
import { onMounted, ref } from "vue";

const kok = import.meta.env.BASE_URL;
const kampanya = ref(null);
// fault: the page has this twice, and each asks by itself
onMounted(async () => { kampanya.value = await (await fetch(kok + "kampanya.json")).json(); });
</script>

<template>
  <!-- fault: 2400 pixels wide, shown with 120 -->
  <p v-if="kampanya"><img :src="kok + 'urunler/afis.jpg'" alt="" width="120" height="80" /> {{ kampanya.ad }}: %{{ kampanya.yuzde }}</p>
</template>
