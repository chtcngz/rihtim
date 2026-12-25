<script setup>
import { onMounted, reactive, ref } from "vue";

const mode = import.meta.env.DEV ? "vite dev" : "nginx";
const products = ref([]);
const orders = ref([]);
const backends = ref({});
const error = ref("");
const form = reactive({ name: "", price: 10, stock: 5 });

async function api(path, method = "GET", body) {
  const res = await fetch("/api" + path, {
    method,
    headers: body ? { "Content-Type": "application/json" } : {},
    body: body && JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status}`);
  return res.status === 204 ? null : res.json();
}

async function load() {
  products.value = (await api("/catalog/products")).sort((a, b) => a.id - b.id);
  orders.value = await api("/orders");
  backends.value = await api("/orders/whoami");
}

async function run(action) {
  error.value = "";
  try {
    await action();
    await load();
  } catch (e) {
    error.value = e.message;
  }
}

const add = () => run(async () => {
  await api("/catalog/products", "POST", form);
  form.name = "";
});
const raise = (p) => run(() => api(`/catalog/products/${p.id}`, "PUT", { ...p, price: p.price + 1 }));
const remove = (p) => run(() => api(`/catalog/products/${p.id}`, "DELETE"));
const order = (p) => run(() => api("/orders", "POST", { productId: p.id, quantity: 1 }));
const cancel = (o) => run(() => api(`/orders/${o.id}`, "DELETE"));

onMounted(() => run(async () => {}));
</script>

<template>
  <main>
    <h1>Dükkân</h1>
    <p id="where">
      Arayüz: <b>{{ mode }}</b> · order-service: <b>{{ backends.host }}</b> · catalog-service:
      <b>{{ backends.catalog?.host }}</b>
      <button id="refresh" @click="run(async () => {})">Yenile</button>
    </p>
    <p v-if="error" id="error">{{ error }}</p>

    <h2>Ürünler</h2>
    <form @submit.prevent="add">
      <input id="name" v-model="form.name" placeholder="Ad" required />
      <input v-model.number="form.price" type="number" min="0" />
      <input v-model.number="form.stock" type="number" min="0" />
      <button id="add">Ekle</button>
    </form>
    <table id="products">
      <tr v-for="p in products" :key="p.id">
        <td>{{ p.name }}</td>
        <td>{{ p.price }} ₺</td>
        <td>stok {{ p.stock }}</td>
        <td>
          <button class="order" @click="order(p)">Sipariş ver</button>
          <button class="raise" @click="raise(p)">+1 ₺</button>
          <button class="remove" @click="remove(p)">Sil</button>
        </td>
      </tr>
    </table>

    <h2>Siparişler</h2>
    <table id="orders">
      <tr v-for="o in orders" :key="o.id">
        <td>{{ o.quantity }} × {{ o.productName }}</td>
        <td>{{ o.total }} ₺</td>
        <td><button class="cancel" @click="cancel(o)">İptal</button></td>
      </tr>
    </table>
  </main>
</template>

<style>
body { font: 16px system-ui, sans-serif; margin: 2rem auto; max-width: 46rem; }
table { border-collapse: collapse; width: 100%; }
td { border-top: 1px solid #ccc; padding: 0.4rem; }
#error { color: #b00020; }
</style>
