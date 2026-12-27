<script setup>
import { number, pages } from "../format.js";

const page = defineModel({ type: Number, required: true });
defineProps({ total: { type: Number, required: true }, size: { type: Number, required: true } });
</script>

<template>
  <div class="pager">
    <button :disabled="page === 0" @click="page--">Önceki</button>
    <span>{{ number(page + 1) }} / {{ number(pages(total, size)) }} · {{ number(total) }} kayıt</span>
    <button :disabled="page + 1 >= pages(total, size)" @click="page++">Sonraki</button>
  </div>
</template>
