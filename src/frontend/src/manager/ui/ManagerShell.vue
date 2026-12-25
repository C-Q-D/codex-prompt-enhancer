<script setup lang="ts">
import ManagerIcon from "./ManagerIcon.vue";
import ManagerToast from "./ManagerToast.vue";

defineEmits<{ storage: [] }>();
</script>

<template>
  <div class="manager-shell">
    <aside class="manager-sidebar" aria-label="提示词库">
      <div class="brand"><span class="logo"><ManagerIcon name="terminal" /></span>元提示词管理</div>
      <slot name="sidebar" />
      <div class="fill" v-if="!$slots.sidebar" />
      <hr />
      <button type="button" class="storage" @click="$emit('storage')">
        <ManagerIcon name="storage" />
        管理存储目录
        <ManagerIcon name="chevron" />
      </button>
    </aside>
    <main class="manager-main">
      <header class="manager-header">
        <slot name="header"><b>元提示词管理</b></slot>
      </header>
      <article class="manager-content">
        <slot />
      </article>
    </main>
    <ManagerToast />
  </div>
</template>

<style scoped>
.manager-shell {
  display: grid;
  width: 100%;
  height: 100vh;
  min-width: 870px;
  min-height: 580px;
  padding: 18px;
  grid-template-columns: clamp(270px, 24vw, 320px) minmax(0, 1fr);
  gap: 16px;
  background: linear-gradient(#eef1f6, #e4e8f0);
}

.manager-sidebar,
.manager-header,
.manager-content {
  border: 1px solid #ffffffc9;
  border-radius: 22px;
  background: #ffffffba;
  box-shadow: 0 2px 4px #23355209, 0 9px 24px #23355208;
  padding: 12px;
}

.manager-sidebar, .manager-main {
  display: flex;
  flex-direction: column;
  min-height: 0;
  min-width: 0;
}

.brand {
  display: flex;
  align-items: center;
  gap: 9px;
  font-size: 17px;
  font-weight: 700;
  padding: 10px 6px 28px;
}

.logo {
  display: grid;
  flex: none;
  place-items: center;
  width: 32px;
  height: 32px;
  border-radius: 9px;
  background: #242a35;
  color: white;
}

.logo svg { width: 21px; height: 21px; }

.manager-sidebar hr {
  width: calc(100% - 14px);
  margin: 10px 7px;
  border-color: #dce1e8;
}

.storage {
  justify-content: flex-start;
  padding: 10px;
  color: #646e7d;
}

.storage svg:last-child { margin-left: auto; width: 14px; }

.manager-header {
  display: flex;
  align-items: center;
  gap: 9px;
  flex: 0 0 66px;
  min-width: 0;
  border-radius: 18px;
  padding: 12px 16px;
}

.manager-content {
  flex: 1;
  margin-top: 16px;
  overflow: auto;
  border-radius: 20px;
  background: #ffffffed;
  box-shadow: 0 1px 3px #0f172a14;
  padding: 24px;
}
@media (max-height: 800px) {
  .brand { padding: 5px 6px 15px; }
}
</style>
