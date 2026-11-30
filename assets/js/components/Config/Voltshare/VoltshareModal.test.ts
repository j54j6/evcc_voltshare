import { flushPromises, mount } from "@vue/test-utils";
import { defineComponent } from "vue";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import VoltshareModal from "./VoltshareModal.vue";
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

const baseSettings: VoltshareSettings = {
  enabled: true,
  backendUrl: "https://example.supabase.co",
  anonKey: "anon",
  allowConfig: true,
  managed: false,
  controllerId: "c1",
  linked: false,
  pairingCode: "ABCD1234",
  pairingExpiresAt: new Date(Date.now() + 600000).toISOString(),
  qrPayload: "voltshare://pair?code=ABCD1234",
};

const baseState: Voltshare = {
  config: { enabled: true, backendUrl: baseSettings.backendUrl, allowConfig: true, managed: false },
  status: { registered: true, connected: true, linked: false, controllerId: "c1" },
};

const mountModal = async (settings: Partial<VoltshareSettings>, state: Voltshare = baseState) => {
  vi.mocked(api.get).mockResolvedValue({ data: { ...baseSettings, ...settings } });
  const wrapper = mount(VoltshareModal, {
    props: { voltshare: state },
    global: {
      mocks: { $t: (key: string) => key },
      stubs: { GenericModal: GenericModalStub },
    },
  });
  await flushPromises();
  return wrapper;
};

describe("VoltshareModal", () => {
  beforeEach(() => {
    vi.mocked(api.get).mockReset();
    vi.mocked(api.post).mockReset();
  });

  test("shows QR and formatted code when registered and not linked", async () => {
    const wrapper = await mountModal({});
    await vi.waitFor(() => expect(wrapper.find("[data-testid=voltshare-qr]").exists()).toBe(true));
    expect(wrapper.get("[data-testid=voltshare-code]").text()).toBe("ABCD-1234");
    expect(wrapper.find("[data-testid=voltshare-linked]").exists()).toBe(false);
  });

  test("hides pairing and offers reset when linked", async () => {
    const state: Voltshare = {
      ...baseState,
      status: { registered: true, connected: true, linked: true },
    };
    const wrapper = await mountModal({ linked: true, pairingCode: "", qrPayload: "" }, state);
    expect(wrapper.find("[data-testid=voltshare-qr]").exists()).toBe(false);
    expect(wrapper.find("[data-testid=voltshare-linked]").exists()).toBe(true);
    expect(wrapper.find("[data-testid=voltshare-reset]").exists()).toBe(true);
  });

  test("managed mode is read-only", async () => {
    const state: Voltshare = {
      ...baseState,
      config: { ...baseState.config!, managed: true },
    };
    const wrapper = await mountModal({ managed: true }, state);
    const inputs = wrapper.findAll("input");
    expect(inputs.length).toBe(4);
    inputs.forEach((input) => expect(input.attributes("disabled")).toBeDefined());
    expect(wrapper.find("[data-testid=voltshare-save]").exists()).toBe(false);
    expect(wrapper.find("[data-testid=voltshare-managed]").exists()).toBe(true);
  });

  test("save posts the form body", async () => {
    vi.mocked(api.post).mockResolvedValue({ data: {} });
    const wrapper = await mountModal({});
    await wrapper.get("#voltshareBackendUrl").setValue("https://other.example.com");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(api.post).toHaveBeenCalledWith("config/voltshare", {
      enabled: true,
      backendUrl: "https://other.example.com",
      anonKey: "anon",
      allowConfig: true,
    });
  });

  test("new code requests a pairing code and shows it", async () => {
    vi.mocked(api.post).mockResolvedValue({
      data: {
        pairingCode: "WXYZ5678",
        pairingExpiresAt: new Date(Date.now() + 600000).toISOString(),
        qrPayload: "voltshare://pair?code=WXYZ5678",
      },
    });
    const wrapper = await mountModal({});
    await wrapper.get("[data-testid=voltshare-new-code]").trigger("click");
    await flushPromises();
    expect(api.post).toHaveBeenCalledWith("config/voltshare/pairingcode");
    expect(wrapper.get("[data-testid=voltshare-code]").text()).toBe("WXYZ-5678");
  });

  test("reset asks for confirmation", async () => {
    const state: Voltshare = {
      ...baseState,
      status: { registered: true, connected: true, linked: true },
    };
    vi.mocked(api.post).mockResolvedValue({ data: {} });
    const confirm = vi.fn().mockReturnValue(false);
    vi.stubGlobal("confirm", confirm);
    const wrapper = await mountModal({ linked: true }, state);
    await wrapper.get("[data-testid=voltshare-reset]").trigger("click");
    expect(api.post).not.toHaveBeenCalled();
    confirm.mockReturnValue(true);
    await wrapper.get("[data-testid=voltshare-reset]").trigger("click");
    await flushPromises();
    expect(api.post).toHaveBeenCalledWith("config/voltshare/reset");
    confirm.mockRestore();
  });

  test("reset is available when not linked and not managed", async () => {
    const wrapper = await mountModal({});
    expect(wrapper.find("[data-testid=voltshare-reset]").exists()).toBe(true);
    expect(wrapper.find("[data-testid=voltshare-identity-rejected]").exists()).toBe(false);
    expect(wrapper.get("[data-testid=voltshare-reset]").classes()).toContain("btn-outline-danger");
  });

  test("rejected identity highlights reset with explanation", async () => {
    const state: Voltshare = {
      ...baseState,
      status: { ...baseState.status!, identityRejected: true },
    };
    const wrapper = await mountModal({}, state);
    expect(wrapper.find("[data-testid=voltshare-identity-rejected]").exists()).toBe(true);
    expect(wrapper.get("[data-testid=voltshare-reset]").classes()).toContain("btn-danger");
  });

  test("managed hides reset", async () => {
    const state: Voltshare = {
      ...baseState,
      config: { ...baseState.config!, managed: true },
    };
    const wrapper = await mountModal({ managed: true }, state);
    expect(wrapper.find("[data-testid=voltshare-reset]").exists()).toBe(false);
  });
});
