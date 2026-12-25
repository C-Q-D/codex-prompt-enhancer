<script setup lang="ts">
defineProps<{ bright?: boolean }>();
</script>

<template>
  <span class="active-mark" :class="{ bright }" role="img" aria-label="使用中" title="使用中">
    <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3.2 8.3 6.5 11.5 12.9 4.9" /></svg>
  </span>
</template>

<style scoped>
.active-mark {
  display: grid;
  place-items: center;
  width: 16px;
  height: 16px;
  flex: none;
  border-radius: 50%;
  background: linear-gradient(135deg, #20dce7 5%, #4174ef 34%, #893ee5 61%, #ff56ac 92%);
  color: white;
  box-shadow: inset 0 1px 0 #ffffff52, 0 1px 4px #6539cb35;
}
.active-mark.bright {
  background: linear-gradient(135deg, #58fff1 5%, #6bc6ff 34%, #bb98ff 62%, #ff89cf 92%);
  color: #171932;
  box-shadow: 0 0 7px #9a84ff55;
}
.active-mark svg {
  width: 12px;
  height: 12px;
  fill: none;
  stroke: currentColor;
  stroke-width: 2.3;
  stroke-linecap: round;
  stroke-linejoin: round;
}
</style>