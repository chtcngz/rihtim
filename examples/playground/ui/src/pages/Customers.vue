<script setup>
import { ref } from "vue";
import { api } from "../api.js";
import { useList } from "../list.js";
import { number, time } from "../format.js";
import Pager from "../parts/Pager.vue";

const COUNTRIES = ["TR", "DE", "FR", "NL", "GB", "US", "ES", "IT", "SE", "JP"];
const q = ref("");
const { size, items, total, page, error, run } = useList("/catalog/customers", () => ({ q: q.value }));
const editing = ref(null);

const add = () => (editing.value = { fullName: "", email: "", country: "TR", loyaltyPoints: 0, newsletter: false });
async function save() {
  const c = editing.value;
  const ok = await run(() => (c.id ? api(`/catalog/customers/${c.id}`, "PUT", c) : api("/catalog/customers", "POST", c)));
  if (ok) editing.value = null;
}
const remove = (c) => confirm(`${c.fullName} silinsin mi?`) && run(() => api(`/catalog/customers/${c.id}`, "DELETE"));
</script>

<template>
  <div class="head">
    <h1>Müşteriler</h1>
    <input v-model="q" type="search" placeholder="Ad ya da e-posta ara" />
    <button class="primary" @click="add">Yeni müşteri</button>
  </div>
  <p v-if="error" class="error">{{ error }}</p>
  <form v-if="editing" class="card form" @submit.prevent="save">
    <label>Ad soyad <input v-model="editing.fullName" required /></label>
    <label>E-posta <input v-model="editing.email" type="email" required /></label>
    <label>Ülke <select v-model="editing.country"><option v-for="c in COUNTRIES" :key="c">{{ c }}</option></select></label>
    <label>Puan <input v-model.number="editing.loyaltyPoints" type="number" min="0" required /></label>
    <label class="check"><input v-model="editing.newsletter" type="checkbox" /> Bülten</label>
    <div><button class="primary">Kaydet</button> <button type="button" @click="editing = null">Vazgeç</button></div>
  </form>
  <table>
    <thead><tr><th>No</th><th>Ad</th><th>E-posta</th><th>Ülke</th><th class="right">Puan</th><th>Kayıt</th><th></th></tr></thead>
    <tbody>
      <tr v-for="c in items" :key="c.id">
        <td class="dim">{{ c.id }}</td>
        <td>{{ c.fullName }}</td>
        <td>{{ c.email }}</td>
        <td>{{ c.country }}</td>
        <td class="right">{{ number(c.loyaltyPoints) }}</td>
        <td class="dim">{{ time(c.createdAt) }}</td>
        <td class="right"><button @click="editing = { ...c }">Düzenle</button> <button @click="remove(c)">Sil</button></td>
      </tr>
    </tbody>
  </table>
  <Pager v-model="page" :total="total" :size="size" />
</template>
