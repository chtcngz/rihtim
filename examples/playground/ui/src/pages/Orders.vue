<script setup>
import { ref } from "vue";
import { api } from "../api.js";
import { useList } from "../list.js";
import { METHOD, SHIPMENT, STATUS, canCancel, money, time } from "../format.js";
import Pager from "../parts/Pager.vue";

const status = ref("");
const { size, items, total, page, error, load, run } = useList("/orders", () => ({ status: status.value }));
const open = ref(null);
const placing = ref(null);

const show = (id) => run(async () => (open.value = await api(`/orders/${id}`)));
const cancel = (id) => run(async () => {
  await api(`/orders/${id}/cancel`, "POST");
  open.value = await api(`/orders/${id}`);
});
const add = () => (placing.value = { customerId: 1, note: "", items: [{ productId: 1, quantity: 1 }] });
const place = () => run(async () => {
  const { id } = await api("/orders", "POST", placing.value);
  placing.value = null;
  open.value = await api(`/orders/${id}`);
});
</script>

<template>
  <div class="head">
    <h1>Siparişler</h1>
    <select id="status" v-model="status">
      <option value="">Hepsi</option>
      <option v-for="(label, key) in STATUS" :key="key" :value="key">{{ label }}</option>
    </select>
    <button @click="load">Yenile</button>
    <button id="add" class="primary" @click="add">Yeni sipariş</button>
  </div>
  <p v-if="error" class="error">{{ error }}</p>

  <form v-if="placing" class="card form" @submit.prevent="place">
    <label>Müşteri no <input v-model.number="placing.customerId" type="number" min="1" required /></label>
    <label>Not <input v-model="placing.note" /></label>
    <template v-for="(item, i) in placing.items" :key="i">
      <label>Ürün no <input v-model.number="item.productId" type="number" min="1" required /></label>
      <label>Adet <input v-model.number="item.quantity" type="number" min="1" required /></label>
    </template>
    <div>
      <button id="place" class="primary">Sipariş ver</button>
      <button type="button" @click="placing.items.push({ productId: 1, quantity: 1 })">Ürün ekle</button>
      <button type="button" @click="placing = null">Vazgeç</button>
    </div>
  </form>

  <section v-if="open" id="order" class="card">
    <div class="head">
      <h2>Sipariş #{{ open.order.id }}</h2>
      <span class="tag" :class="open.order.status">{{ STATUS[open.order.status] }}</span>
      <button @click="show(open.order.id)">Yenile</button>
      <button v-if="canCancel(open.order.status)" @click="cancel(open.order.id)">İptal et</button>
      <button @click="open = null">Kapat</button>
    </div>
    <p>{{ open.order.customer }} · {{ time(open.order.createdAt) }} · <b>{{ money(open.order.total) }}</b> {{ open.order.note }}</p>
    <ul>
      <li v-for="i in open.items" :key="i.productId">{{ i.quantity }} × {{ i.name }} ({{ money(i.unitPrice) }})</li>
    </ul>
    <p v-for="p in open.payments" :key="p.paidAt">Ödeme: {{ METHOD[p.method] }}, {{ p.succeeded ? "alındı" : "alınamadı: " + p.failureReason }}, {{ time(p.paidAt) }}</p>
    <p v-if="!open.payments.length" class="dim">Ödeme bekleniyor</p>
    <p v-for="s in open.shipments" :key="s.trackingNo">Kargo: {{ s.carrier }} {{ s.trackingNo }}, {{ SHIPMENT[s.status] }}</p>
  </section>

  <table id="orders">
    <thead><tr><th>No</th><th>Müşteri</th><th>Durum</th><th class="right">Tutar</th><th>Tarih</th></tr></thead>
    <tbody>
      <tr v-for="o in items" :key="o.id" class="link" @click="show(o.id)">
        <td>#{{ o.id }}</td>
        <td>{{ o.customer }}</td>
        <td><span class="tag" :class="o.status">{{ STATUS[o.status] }}</span></td>
        <td class="right">{{ money(o.total) }}</td>
        <td class="dim">{{ time(o.createdAt) }}</td>
      </tr>
    </tbody>
  </table>
  <Pager v-model="page" :total="total" :size="size" />
</template>
