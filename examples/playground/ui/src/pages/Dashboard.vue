<script setup>
import { computed, onMounted, onUnmounted, ref } from "vue";
import { api } from "../api.js";
import { STATUS, money, number, time } from "../format.js";

const summary = ref(null);
const latest = ref([]);
const error = ref("");
let timer;

const most = computed(() => Math.max(1, ...(summary.value?.byStatus || []).map((s) => s.count)));

async function load() {
  try {
    [summary.value, { items: latest.value }] = await Promise.all([api("/orders/summary"), api("/orders?size=8")]);
    error.value = "";
  } catch (e) {
    error.value = e.message;
  }
}
onMounted(() => {
  load();
  timer = setInterval(load, 3000);
});
onUnmounted(() => clearInterval(timer));
</script>

<template>
  <h1>Özet</h1>
  <p v-if="error" class="error">{{ error }}</p>
  <div v-if="summary" class="cards">
    <div class="card"><small>Son 24 saatte sipariş</small><b id="orders-today">{{ number(summary.last24Hours.orders) }}</b></div>
    <div class="card"><small>Son 24 saatte ciro</small><b>{{ money(summary.last24Hours.revenue) }}</b></div>
    <div class="card wide">
      <small>Durumlarına göre siparişler</small>
      <div v-for="s in summary.byStatus" :key="s.status" class="bar">
        <span>{{ STATUS[s.status] }}</span>
        <i :style="{ width: (s.count / most) * 100 + '%' }"></i>
        <span>{{ number(s.count) }}</span>
      </div>
    </div>
  </div>
  <h2>Son siparişler</h2>
  <table>
    <tbody>
      <tr v-for="o in latest" :key="o.id">
        <td>#{{ o.id }}</td>
        <td>{{ o.customer }}</td>
        <td><span class="tag" :class="o.status">{{ STATUS[o.status] }}</span></td>
        <td class="right">{{ money(o.total) }}</td>
        <td class="right dim">{{ time(o.createdAt) }}</td>
      </tr>
    </tbody>
  </table>
</template>
