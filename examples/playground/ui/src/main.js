import { createApp } from "vue";
import { createRouter, createWebHistory } from "vue-router";
import App from "./App.vue";
import Dashboard from "./pages/Dashboard.vue";
import Products from "./pages/Products.vue";
import Customers from "./pages/Customers.vue";
import Orders from "./pages/Orders.vue";
import Lab from "./pages/Lab.vue";
import "./style.css";

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: "/", component: Dashboard, meta: { title: "Özet" } },
    { path: "/urunler", component: Products, meta: { title: "Ürünler" } },
    { path: "/musteriler", component: Customers, meta: { title: "Müşteriler" } },
    { path: "/siparisler", component: Orders, meta: { title: "Siparişler" } },
    { path: "/deneme", component: Lab, meta: { title: "Sorun üret" } },
    { path: "/:rest(.*)", redirect: "/" },
  ],
});

createApp(App).use(router).mount("#app");
