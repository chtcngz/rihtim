<script setup>
import { onMounted, ref } from "vue";
import { api } from "../api.js";
import { useList } from "../list.js";
import { money } from "../format.js";
import Pager from "../parts/Pager.vue";

const q = ref("");
const { size, items, total, page, error, run } = useList("/catalog/products", () => ({ q: q.value }));
const categories = ref([]);
const editing = ref(null);

onMounted(() => run(async () => (categories.value = await api("/catalog/categories"))));

const categoryName = (id) => categories.value.find((c) => c.id === id)?.name;
const add = () => (editing.value = { sku: "YENI-" + Date.now().toString(36).toUpperCase(), name: "", categoryId: 5, price: 100, stock: 50, active: true });

async function save() {
  const p = editing.value;
  const ok = await run(() => (p.id ? api(`/catalog/products/${p.id}`, "PUT", p) : api("/catalog/products", "POST", p)));
  if (ok) editing.value = null;
}
const remove = (p) => confirm(`${p.name} silinsin mi?`) && run(() => api(`/catalog/products/${p.id}`, "DELETE"));
</script>

<template>
  <div class="head">
    <h1>Ürünler</h1>
    <input id="q" v-model="q" type="search" placeholder="Ad ya da SKU ara" />
    <button id="add" class="primary" @click="add">Yeni ürün</button>
  </div>
  <p v-if="error" class="error">{{ error }}</p>
  <form v-if="editing" class="card form" @submit.prevent="save">
    <label>SKU <input v-model="editing.sku" required /></label>
    <label>Ad <input id="name" v-model="editing.name" required /></label>
    <label>Kategori
      <select v-model="editing.categoryId"><option v-for="c in categories" :key="c.id" :value="c.id">{{ c.name }}</option></select>
    </label>
    <label>Fiyat <input v-model.number="editing.price" type="number" min="0.01" step="0.01" required /></label>
    <label>Stok <input v-model.number="editing.stock" type="number" min="0" required /></label>
    <label class="check"><input v-model="editing.active" type="checkbox" /> Satışta</label>
    <div><button id="save" class="primary">Kaydet</button> <button type="button" @click="editing = null">Vazgeç</button></div>
  </form>
  <table id="products">
    <thead><tr><th>SKU</th><th>Ad</th><th>Kategori</th><th class="right">Fiyat</th><th class="right">Stok</th><th></th></tr></thead>
    <tbody>
      <tr v-for="p in items" :key="p.id" :class="{ off: !p.active }">
        <td class="dim">{{ p.sku }}</td>
        <td>{{ p.name }}</td>
        <td>{{ categoryName(p.categoryId) }}</td>
        <td class="right">{{ money(p.price) }}</td>
        <td class="right">{{ p.stock }}</td>
        <td class="right"><button @click="editing = { ...p }">Düzenle</button> <button @click="remove(p)">Sil</button></td>
      </tr>
    </tbody>
  </table>
  <Pager v-model="page" :total="total" :size="size" />
</template>
