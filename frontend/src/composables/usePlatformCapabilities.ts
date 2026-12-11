import { isMyGo } from "mygo-runtime";
import { inject, onMounted, provide, shallowRef, type InjectionKey, type ShallowRef } from "vue";
import { AppService, type PlatformCapabilities } from "../mygo";

const desktop: PlatformCapabilities = {
  desktopWindow: true,
  externalFiles: true,
  recycleFiles: true,
  credentialStorage: true,
  foregroundClipboard: false,
};
const platformKey: InjectionKey<ShallowRef<PlatformCapabilities>> = Symbol("platformCapabilities");

export function providePlatformCapabilities() {
  const capabilities = shallowRef(desktop);
  provide(platformKey, capabilities);
  onMounted(async () => {
    if (isMyGo() && AppService.getPlatformCapabilities) {
      capabilities.value = await AppService.getPlatformCapabilities().catch(() => desktop);
    }
  });
  return capabilities;
}

export function usePlatformCapabilities() {
  return inject(platformKey, () => shallowRef(desktop), true);
}
