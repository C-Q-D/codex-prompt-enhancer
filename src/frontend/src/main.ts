import { createApp } from "vue";

const params = new URLSearchParams(location.search);
const page = params.has("verify-example")
  ? import("./manager/FoundationExample.vue")
  : params.has("verify-manager")
    ? import("./manager/example/WorkspaceExample.vue")
    : import("./manager/ManagerWorkspace.vue");

void page.then(({ default: component }) => createApp(component).mount("#app"));
