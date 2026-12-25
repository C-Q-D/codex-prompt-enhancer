import { createBridge } from "./bridge";
import type { PageIdentity } from "./bridge";
import { installController } from "./controller/index";

type InjectionGlobals = typeof globalThis & {
  __cpeIdentity?: PageIdentity;
  __cpeSend?: (raw: string) => void;
  __cpeReceive?: (message: unknown) => boolean;
  __cpeReconnect?: () => void;
  __cpeDispose?: () => void;
};

const page = globalThis as InjectionGlobals;
const identity = page.__cpeIdentity;

if (identity && typeof page.__cpeSend === "function" && !page.__cpeReceive) {
  const bridge = createBridge(identity, (raw) => {
    if (typeof page.__cpeSend !== "function") {
      throw new Error("Enhancer bridge is disconnected");
    }
    page.__cpeSend(raw);
  });
  const controller = installController(bridge);
  const announce = () => {
    bridge.send({ type: "page.ready" });
    controller.announceSession();
  };
  const dispose = () => {
    delete page.__cpeReceive;
    delete page.__cpeReconnect;
    delete page.__cpeDispose;
    controller.dispose();
  };

  page.__cpeReceive = (message) => bridge.receive(message);
  page.__cpeReconnect = announce;
  page.__cpeDispose = dispose;
  try {
    announce();
  } catch (error) {
    dispose();
    throw error;
  }
}
