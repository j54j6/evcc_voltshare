<template>
	<div>
		<p class="text-muted">{{ $t("config.voltshare.qrScan") }}</p>
		<div class="text-center my-3">
			<img
				v-if="qrDataUrl"
				:src="qrDataUrl"
				alt="QR Code"
				class="qr-code"
				data-testid="voltshare-qr"
			/>
		</div>
		<div class="text-center">
			<div class="small text-muted">{{ $t("config.voltshare.pairingCode") }}</div>
			<div class="fs-3 font-monospace" data-testid="voltshare-code">{{ formattedCode }}</div>
			<div class="small text-muted" data-testid="voltshare-expiry">{{ expiryLabel }}</div>
		</div>
		<div class="d-flex justify-content-center mt-3">
			<button
				type="button"
				class="btn btn-outline-secondary btn-sm"
				data-testid="voltshare-new-code"
				@click="$emit('refresh')"
			>
				{{ $t("config.voltshare.newCode") }}
			</button>
		</div>
	</div>
</template>

<script lang="ts">
import { defineComponent } from "vue";
import QRCode from "qrcode";
import formatter from "@/mixins/formatter";
import minuteTicker from "@/mixins/minuteTicker";

export default defineComponent({
	name: "VoltsharePairing",
	mixins: [formatter, minuteTicker],
	props: {
		code: { type: String, required: true },
		expiresAt: { type: String, default: "" },
		qrPayload: { type: String, required: true },
	},
	emits: ["refresh"],
	data() {
		return {
			qrDataUrl: null as string | null,
		};
	},
	computed: {
		formattedCode(): string {
			const plain = this.code.replace(/[^a-zA-Z0-9]/g, "").toUpperCase();
			if (plain.length !== 8) return this.code;
			return `${plain.slice(0, 4)}-${plain.slice(4)}`;
		},
		expiryLabel(): string {
			void this.everyMinute;
			if (!this.expiresAt) return "";
			const ms = new Date(this.expiresAt).getTime() - Date.now();
			if (ms <= 0) return this.$t("config.voltshare.codeExpired");
			return this.$t("config.voltshare.codeExpiresIn", { time: this.fmtTimeAgo(ms) });
		},
	},
	watch: {
		qrPayload: {
			immediate: true,
			async handler(payload: string) {
				if (!payload) return;
				try {
					this.qrDataUrl = await QRCode.toDataURL(payload, { width: 200, margin: 1 });
				} catch {
					this.qrDataUrl = null;
				}
			},
		},
	},
});
</script>

<style scoped>
.qr-code {
	image-rendering: pixelated;
}
</style>
