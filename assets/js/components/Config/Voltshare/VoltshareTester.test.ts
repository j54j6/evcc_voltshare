import { flushPromises, mount } from "@vue/test-utils";
import { defineComponent } from "vue";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import VoltshareModal from "./VoltshareModal.vue";
import VoltsharePairing from "./VoltsharePairing.vue";
import api from "@/api";
import type { Voltshare, VoltshareSettings } from "@/types/evcc";

vi.mock("@/api", () => ({ default: { get: vi.fn(), post: vi.fn() } }));

const GenericModalStub = defineComponent({
  emits: ["open"],
  mounted() {
    this.$emit("open");
  },
  template: "<div><slot /></div>",
});

const settings: VoltshareSettings = {
  enabled: true,
  backendUrl: "https://example.supabase.co",
  anonKey: "anon",
  allowConfig: true,
  managed: false,
  controllerId: "VS-0123456789AB",
  linked: false,
  pairingCode: "",
  pairingExpiresAt: "",
  qrPayload: "",
};

const state = (status: Partial<Voltshare["status"]>, managed = false): Voltshare => ({
  config: { enabled: true, backendUrl: settings.backendUrl, allowConfig: true, managed },
  status: { registered: true, connected: true, linked: false, ...status },
});

const mountModal = async (overrides: Partial<VoltshareSettings>, voltshare: Voltshare) => {
  vi.mocked(api.get).mockResolvedValue({ data: { ...settings, ...overrides } });
  const wrapper = mount(VoltshareModal, {
    props: { voltshare },
    global: {
      mocks: { $t: (key: string) => key },
      stubs: { GenericModal: GenericModalStub },
    },
  });
  await flushPromises();
  return wrapper;
};

const mountPairing = (props: { code: string; expiresAt?: string; qrPayload: string }) =>
  mount(VoltsharePairing, {
    props,
    global: { mocks: { $t: (key: string) => key, $i18n: { locale: "en" } } },
  });

describe("Voltshare tester", () => {
  beforeEach(() => {
    vi.mocked(api.get).mockReset();
    vi.mocked(api.post).mockReset();
  });

  test("formats a lowercase or hyphenated code as XXXX-XXXX", () => {
    expect(
      mountPairing({ code: "abcd1234", qrPayload: "x" }).get("[data-testid=voltshare-code]").text()
    ).toBe("ABCD-1234");
    expect(
      mountPairing({ code: "AB-CD-12-34", qrPayload: "x" })
        .get("[data-testid=voltshare-code]")
        .text()
    ).toBe("ABCD-1234");
  });

  test("shows expired label for a past expiry", () => {
    const wrapper = mountPairing({
      code: "ABCD1234",
      qrPayload: "x",
      expiresAt: new Date(Date.now() - 1000).toISOString(),
    });
    expect(wrapper.get("[data-testid=voltshare-expiry]").text()).toBe(
      "config.voltshare.codeExpired"
    );
  });

  test("not registered shows neither pairing nor new code button", async () => {
    const wrapper = await mountModal({}, state({ registered: false, connected: false }));
    expect(wrapper.find("[data-testid=voltshare-qr]").exists()).toBe(false);
    expect(wrapper.find("[data-testid=voltshare-new-code]").exists()).toBe(false);
  });

  test("managed and linked hides reset", async () => {
    const wrapper = await mountModal(
      { managed: true, linked: true },
      state({ linked: true }, true)
    );
    expect(wrapper.find("[data-testid=voltshare-linked]").exists()).toBe(true);
    expect(wrapper.find("[data-testid=voltshare-reset]").exists()).toBe(false);
  });

  test("managed and registered hides new code", async () => {
    const wrapper = await mountModal({ managed: true }, state({}, true));
    expect(wrapper.find("[data-testid=voltshare-new-code]").exists()).toBe(false);
  });

  test("save error from the server is shown", async () => {
    vi.mocked(api.post).mockRejectedValue({
      response: { data: { error: "invalid settings: backend url: must use https" } },
    });
    const wrapper = await mountModal({}, state({}));
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(wrapper.text()).toContain("invalid settings: backend url: must use https");
  });

  test("status error is shown", async () => {
    const wrapper = await mountModal(
      {},
      state({ connected: false, error: "register: controller_exists" })
    );
    expect(wrapper.text()).toContain("register: controller_exists");
  });
});
