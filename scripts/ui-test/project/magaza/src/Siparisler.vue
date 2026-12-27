<script setup>
import { onMounted, ref } from "vue";

const siparisler = ref([]);
async function getir(no) {
  const yanit = await fetch(`/api/siparisler/${no}`); // fault: the api has no such address
  if (yanit.ok) siparisler.value.push(await yanit.json());
}
onMounted(() => [101, 102, 103].forEach(getir));
</script>

<template>
  <p>{{ siparisler.length }} sipariş</p>
</template>
