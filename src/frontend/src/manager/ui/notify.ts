import { shallowRef } from "vue";

export const notification = shallowRef<{ message: string; error: boolean }>();

export function notify(message: string, error = false) {
  notification.value = { message, error };
}
