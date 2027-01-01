<template>
	<GenericModal
		id="voltshareModal"
		:title="$t('config.voltshare.title')"
		config-modal-name="voltshare"
		data-testid="voltshare-modal"
		@open="onOpen"
	>
		<p>{{ $t("config.voltshare.description") }}</p>
		<ErrorMessage :error="error" />

		<div v-if="managed" class="alert alert-info" data-testid="voltshare-managed">
			{{ $t("config.voltshare.managed") }}
		</div>

		<form @submit.prevent="save">
			<div class="form-check form-switch my-3">
				<input
					id="voltshareEnabled"
					v-model="form.enabled"
					class="form-check-input"
					type="checkbox"
					role="switch"
					:disabled="managed"
				/>
				<label class="form-check-label" for="voltshareEnabled">
					{{ $t("config.voltshare.enableLabel") }}
				</label>
			</div>

			<FormRow id="voltshareBackendUrl" :label="$t('config.voltshare.backendUrl')">
				<input
					id="voltshareBackendUrl"
					v-model="form.backendUrl"
					type="url"
					class="form-control border"
					:disabled="managed"
				/>
			</FormRow>

			<FormRow id="voltshareAnonKey" :label="$t('config.voltshare.anonKey')">
				<input
					id="voltshareAnonKey"
					v-model="form.anonKey"
					type="text"
					class="form-control border font-monospace"
					autocomplete="off"
					:disabled="managed"
				/>
			</FormRow>

			<div class="form-check form-switch my-3">
				<input
					id="voltshareAllowConfig"
					v-model="form.allowConfig"
					class="form-check-input"
					type="checkbox"
					role="switch"
					:disabled="managed"
				/>
				<div class="form-check-label">
					<label for="voltshareAllowConfig">
						{{ $t("config.voltshare.allowConfig") }}
					</label>
					<div class="small text-muted">{{ $t("config.voltshare.allowConfigHelp") }}</div>
				</div>
			</div>

			<div v-if="!managed" class="d-flex justify-content-end">
				<button
					type="submit"
					class="btn btn-primary"
					data-testid="voltshare-save"
					:disabled="saving"
				>
					{{ $t("config.voltshare.save") }}
				</button>
			</div>
		</form>

		<hr class="my-4" />

		<div data-testid="voltshare-status">
			<div v-if="status.connected" class="text-primary">
				{{ $t("config.voltshare.connected") }}
			</div>
			<div v-else :class="form.enabled ? 'text-danger' : 'small'">
				{{ $t("config.voltshare.disconnected") }}
			</div>
			<ErrorMessage v-if="status.error" :error="status.error" class="mt-2 mb-0" />
		</div>

		<p v-if="linked" class="mt-4 text-primary" data-testid="voltshare-linked">
			{{ $t("config.voltshare.linked") }}
		</p>

		<VoltsharePairing
			v-else-if="showPairing"
			class="mt-4"
			:code="settings.pairingCode ?? ''"
			:expires-at="settings.pairingExpiresAt"
			:qr-payload="settings.qrPayload ?? ''"
			@refresh="newCode"
		/>
		<div v-else-if="status.registered" class="mt-4">
			<button
				v-if="!managed"
				type="button"
				class="btn btn-outline-secondary btn-sm"
				data-testid="voltshare-new-code"
				@click="newCode"
			>
				{{ $t("config.voltshare.newCode") }}
			</button>
		</div>

		<div v-if="!managed" class="mt-4">
			<div
				v-if="status.identityRejected"
				class="alert alert-danger"
				data-testid="voltshare-identity-rejected"
			>
				{{ $t("config.voltshare.identityRejected") }}
			</div>
			<button
				type="button"
				class="btn btn-sm"
				:class="status.identityRejected ? 'btn-danger' : 'btn-outline-danger'"
				data-testid="voltshare-reset"
				@click="reset"
			>
				{{ $t("config.voltshare.reset") }}
			</button>
		</div>
	</GenericModal>
</template>

<script lang="ts">
import { defineComponent, type PropType } from "vue";
import GenericModal from "../../Helper/GenericModal.vue";
import ErrorMessage from "../../Helper/ErrorMessage.vue";
import FormRow from "../FormRow.vue";
import VoltsharePairing from "./VoltsharePairing.vue";
import api from "@/api";
import type {
	Voltshare,
	VoltshareSettings,
	VoltshareStatus,
	VoltsharePairing as Pairing,
} from "@/types/evcc";
import type { AxiosError } from "axios";

const emptySettings: VoltshareSettings = {
	enabled: false,
	backendUrl: "",
	anonKey: "",
	allowConfig: false,
	managed: false,
	linked: false,
};

export default defineComponent({
	name: "VoltshareModal",
	components: { GenericModal, ErrorMessage, FormRow, VoltsharePairing },
	props: {
		voltshare: { type: Object as PropType<Voltshare | undefined>, default: undefined },
	},
	data() {
		return {
			error: null as string | null,
			saving: false,
			settings: { ...emptySettings } as VoltshareSettings,
			form: {
				enabled: false,
				backendUrl: "",
				anonKey: "",
				allowConfig: false,
			},
		};
	},
	computed: {
		status(): VoltshareStatus {
			return (
				this.voltshare?.status ?? {
					registered: false,
					connected: false,
					linked: false,
				}
			);
		},
		managed(): boolean {
			return this.voltshare?.config?.managed ?? this.settings.managed;
		},
		linked(): boolean {
			return this.status.linked || this.settings.linked;
		},
		showPairing(): boolean {
			return (
				this.status.registered && !!this.settings.pairingCode && !!this.settings.qrPayload
			);
		},
	},
	watch: {
		"status.linked"() {
			this.loadSettings();
		},
		"status.registered"() {
			this.loadSettings();
		},
	},
	methods: {
		async onOpen() {
			this.error = null;
			await this.loadSettings();
		},
		async loadSettings() {
			try {
				const res = await api.get("config/voltshare");
				this.settings = res.data as VoltshareSettings;
				this.form = {
					enabled: this.settings.enabled,
					backendUrl: this.settings.backendUrl,
					anonKey: this.settings.anonKey,
					allowConfig: this.settings.allowConfig,
				};
			} catch (err) {
				this.handleError(err);
			}
		},
		async save() {
			this.saving = true;
			try {
				this.error = null;
				await api.post("config/voltshare", this.form);
				await this.loadSettings();
			} catch (err) {
				this.handleError(err);
			} finally {
				this.saving = false;
			}
		},
		async newCode() {
			try {
				this.error = null;
				const res = await api.post("config/voltshare/pairingcode");
				const pairing = res.data as Pairing;
				this.settings = { ...this.settings, ...pairing };
			} catch (err) {
				this.handleError(err);
			}
		},
		async reset() {
			if (!window.confirm(this.$t("config.voltshare.confirmReset"))) {
				return;
			}
			try {
				this.error = null;
				await api.post("config/voltshare/reset");
				await this.loadSettings();
			} catch (err) {
				this.handleError(err);
			}
		},
		handleError(err: unknown) {
			const axiosErr = err as AxiosError<{ error: string }>;
			this.error = axiosErr.response?.data?.error || axiosErr.message || String(err);
		},
	},
});
</script>
