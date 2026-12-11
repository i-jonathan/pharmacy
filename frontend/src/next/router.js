import { createRouter, createWebHistory } from "vue-router";

const routes = [
  // Redirect old /dashboard path to root (v2)
  {
    path: "/dashboard",
    redirect: "/",
  },
  {
    path: "/",
    name: "dashboard",
    component: () => import("./components/DashboardView.vue"),
    meta: { title: "Dashboard", subtitle: "Overview of your pharmacy operations" },
  },
  {
    path: "/low-stock",
    name: "low-stock",
    component: () => import("./components/LowStockPage.vue"),
    meta: { title: "Low Stock Items", parent: "Dashboard", parentRoute: "dashboard" },
  },
  {
    path: "/expiring",
    name: "expiring",
    component: () => import("./components/ExpiringPage.vue"),
    meta: { title: "Expiring Items", parent: "Dashboard", parentRoute: "dashboard" },
  },
  {
    path: "/pos",
    name: "pos",
    component: () => import("./components/PosView.vue"),
    meta: { title: "Point of Sale", parent: "Dashboard", parentRoute: "dashboard" },
  },
  {
    path: "/sales-history",
    name: "sales-history",
    component: () => import("./views/SalesHistory.vue"),
    meta: { title: "Sales History", parent: "Sales" },
  },
  {
    path: "/customers",
    name: "customers",
    component: () => import("./views/Customers.vue"),
    meta: { title: "Customers", parent: "Sales" },
  },
  {
    path: "/health-checks",
    name: "health-checks",
    component: () => import("./views/HealthChecks.vue"),
    meta: { title: "Health checks", parent: "Sales" },
  },
  {
    path: "/held-sales",
    name: "held-sales",
    component: () => import("./views/HeldSales.vue"),
    meta: { title: "Held Sales", parent: "Sales" },
  },
  {
    path: "/products",
    name: "products",
    component: () => import("./views/ProductList.vue"),
    meta: { title: "Products", parent: "Inventory" },
  },
  {
    path: "/products/import",
    name: "product-import",
    component: () => import("./views/ProductImport.vue"),
    meta: { title: "Import products", parent: "Inventory" },
  },
  {
    path: "/receive-items",
    name: "receive-items",
    component: () => import("./views/ReceiveItems.vue"),
    meta: { title: "Receive Items", parent: "Inventory" },
  },
  {
    path: "/purchase-orders",
    name: "purchase-orders",
    component: () => import("./views/PurchaseOrders.vue"),
    meta: { title: "Purchase Orders", parent: "Inventory" },
  },
  {
    path: "/stock-adjustments",
    name: "stock-adjustments",
    component: () => import("./views/StockAdjustments.vue"),
    meta: { title: "Stock Adjustments", parent: "Inventory" },
  },
  {
    path: "/held-receive-items",
    name: "held-receive-items",
    component: () => import("./views/HeldReceiveItems.vue"),
    meta: { title: "Held Receive Items", parent: "Inventory" },
  },
  {
    path: "/received-items-history",
    name: "received-items-history",
    component: () => import("./views/ReceivedItemsHistory.vue"),
    meta: { title: "Received Items History", parent: "Inventory" },
  },
  {
    path: "/stock-taking",
    name: "stock-taking",
    component: () => import("./views/StockTakingDashboard.vue"),
    meta: { title: "Stock Taking", parent: "Inventory" },
  },
  {
    path: "/stock-taking/:id",
    name: "stock-taking-id",
    component: () => import("./views/StockTakingDashboard.vue"),
    meta: { title: "Stock Taking", parent: "Inventory" },
  },
  {
    path: "/:pathMatch(.*)*",
    name: "not-found",
    component: () => import("./views/NotFoundPage.vue"),
    meta: { title: "Page Not Found" },
  },
];

const router = createRouter({
  history: createWebHistory("/app/"),
  routes,
});

export default router;
