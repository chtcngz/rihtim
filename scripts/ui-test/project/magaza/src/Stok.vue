<script setup>
import { onMounted, ref } from "vue";

const { no } = defineProps({ no: Number });
const adet = ref("…");
onMounted(async () => {
  const yanit = await fetch(`${import.meta.env.BASE_URL}stok/${no}.json`); // fault: a request for every product
  adet.value = (await yanit.json()).adet;
});
</script>

<template><small>stok: {{ adet }}</small></template>
