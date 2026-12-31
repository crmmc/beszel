import { describe, expect, test } from "bun:test"
import { Unit } from "../src/lib/enums"
import {
	alertInfo,
	findInput,
	findTag,
	findTags,
	normalizeText,
	renderEditor,
	wrapperAttrsBeforeId,
} from "./alert-content-fixtures"

describe("AlertContent editor", () => {
	// PRD AC-4, AC-5 / FR-4, FR-5, FR-9: Fahrenheit shows 159.8°F, range 34-210 on input and slider, and accepts 160
	test("renders Fahrenheit display and range for Temperature", async () => {
		const numeric = await renderEditor({ alertKey: "Temperature", value: 71, min: 10, unitTemp: Unit.Fahrenheit })
		expect(numeric.text).toContain("159.8°F")
		const numericInput = findInput(numeric.html, (tag) => tag.includes('type="number"'))
		expect(numericInput).toContain('value="159.8"')
		expect(numericInput).toContain('min="34"')
		expect(numericInput).toContain('max="210"')
		expect(findTag(numeric.html, /<span[^>]*role="slider"[^>]*>/)).toContain('aria-valuemin="34"')
		expect(findTag(numeric.html, /<span[^>]*role="slider"[^>]*>/)).toContain('aria-valuemax="210"')
		expect(numericInput).toContain('aria-labelledby="v-Temperature"')

		// Persisted settings may store the Fahrenheit enum as a string
		const stringForm = await renderEditor({
			alertKey: "Temperature",
			value: 71,
			min: 10,
			unitTemp: String(Unit.Fahrenheit),
		})
		expect(stringForm.text).toContain("159.8°F")
	})

	// PRD AC-5 / design §3.1: Celsius range stays 1-99 with a 71°C display
	test("renders Celsius display and range for Temperature", async () => {
		const { html, text } = await renderEditor({
			alertKey: "Temperature",
			value: 71,
			min: 10,
			unitTemp: Unit.Celsius,
		})
		expect(text).toContain("71°C")
		const input = findInput(html, (tag) => tag.includes('type="number"'))
		expect(input).toContain('value="71"')
		expect(input).toContain('min="1"')
		expect(input).toContain('max="99"')
		const slider = findTag(html, /<span[^>]*role="slider"[^>]*>/)
		expect(slider).toContain('aria-valuemin="1"')
		expect(slider).toContain('aria-valuemax="99"')
	})

	// PRD AC-7 / FR-7: certificate editor uses pluralized "Expires within" wording
	test("renders certificate expiry wording", async () => {
		const days = await renderEditor({ alertKey: "NetworkMonitorCert", value: 14, min: 0 })
		expect(days.text).toContain("Expires within 14 days")
		expect(days.text).not.toContain("Average exceeds")
		const day = await renderEditor({ alertKey: "NetworkMonitorCert", value: 1, min: 0 })
		expect(day.text).toContain("Expires within 1 day")
	})

	// PRD AC-8 / FR-8: enabled alerts with notes show them (Container Health, Package Updates)
	test("renders notes for alerts that define them", async () => {
		const container = await renderEditor({ alertKey: "ContainerHealth", enabled: true, min: 10 })
		expect(container.text).toContain("Notifications may include recent container log excerpts.")
		const packages = await renderEditor({ alertKey: "PackageUpdates", enabled: true, value: 0, min: 0 })
		expect(packages.text).toContain("Only apt, dnf and zypper report security updates")
	})

	// PRD AC-8 / FR-9: enabled alerts without controls keep their description visible
	test("keeps descriptions visible for checked no-control alerts", async () => {
		const reboot = await renderEditor({ alertKey: "Reboot", enabled: true, min: 0 })
		expect(reboot.text).toContain("Triggers when the system restarts")
		const systemd = await renderEditor({ alertKey: "SystemdFailed", enabled: true, min: 0 })
		expect(systemd.text).toContain("Triggers when any systemd service enters the failed state")
	})

	// PRD AC-8 / FR-9: stable alertKey-derived label ids, slider thumb label forwarding, and layout classes
	test("uses stable label ids and layout classes for editor controls", async () => {
		const temperature = await renderEditor({ alertKey: "Temperature", value: 71, min: 10 })
		expect(temperature.html).toContain('id="s-Temperature"')
		expect(temperature.html).toContain('for="s-Temperature"')
		expect(findTag(temperature.html, /<button[^>]*role="switch"[^>]*>/)).toContain('id="s-Temperature"')
		expect(temperature.html).toContain('id="v-Temperature"')
		const thresholdInput = findInput(temperature.html, (tag) => tag.includes('aria-labelledby="v-Temperature"'))
		expect(thresholdInput).toContain('min="1"')
		const thresholdSlider = findTag(
			temperature.html,
			/<span[^>]*role="slider"[^>]*aria-labelledby="v-Temperature"[^>]*>/
		)
		expect(thresholdSlider).toContain('aria-valuemin="1"')
		expect(temperature.html).toContain('id="t-Temperature"')
		expect(findInput(temperature.html, (tag) => tag.includes('aria-labelledby="t-Temperature"'))).toContain(
			'aria-labelledby="t-Temperature"'
		)
		expect(findTag(temperature.html, /<span[^>]*role="slider"[^>]*aria-labelledby="t-Temperature"[^>]*>/)).toContain(
			'aria-labelledby="t-Temperature"'
		)

		const temperatureWrappers = findTags(temperature.html, /<div[^>]*class="[^"]*"[^>]*><p[^>]*id="[vt]-Temperature"/g)
		expect(temperatureWrappers).toHaveLength(2)
		expect(wrapperAttrsBeforeId(temperature.html, "v-Temperature")).not.toContain("col-span-full")
		expect(wrapperAttrsBeforeId(temperature.html, "t-Temperature")).not.toContain("col-span-full")
		expect(temperature.html).toMatch(
			/<div class="grid sm:grid-cols-2[^"]*"[^>]*>.*<div[^>]*><p[^>]*id="v-Temperature".*<div[^>]*><p[^>]*id="t-Temperature"/
		)
		const temperatureLabel = findTag(temperature.html, /<label[^>]*for="s-Temperature"[^>]*>/)
		expect(temperatureLabel).toContain("pb-0")

		const cert = await renderEditor({ alertKey: "NetworkMonitorCert", value: 14, min: 0 })
		expect(wrapperAttrsBeforeId(cert.html, "v-NetworkMonitorCert")).toContain("col-span-full")

		const disabled = await renderEditor({ alertKey: "Temperature", enabled: false })
		expect(findTag(disabled.html, /<label[^>]*for="s-Temperature"[^>]*>/)).not.toContain("pb-0")

		for (const alertKey of ["Reboot", "SystemdFailed"]) {
			const noControls = await renderEditor({ alertKey, enabled: true, min: 0 })
			const label = findTag(noControls.html, new RegExp(`<label[^>]*for="s-${alertKey}"[^>]*>`))
			expect(label).not.toContain("pb-0")
			expect(noControls.text).toContain(alertInfo[alertKey].desc())
		}

		const packages = await renderEditor({ alertKey: "PackageUpdates", enabled: true, value: 0, min: 0 })
		expect(packages.html).toContain('id="v-PackageUpdates"')
		const typeTrigger = findTag(packages.html, /<button[^>]*role="combobox"[^>]*>/)
		expect(typeTrigger).toContain('aria-labelledby="v-PackageUpdates"')
		expect(typeTrigger).toContain("w-full sm:w-64")
		const valueOptionsWrapper = wrapperAttrsBeforeId(packages.html, "v-PackageUpdates")
		expect(valueOptionsWrapper).toContain("col-span-full")

		// Visible label ids derived from alertKey contain no whitespace (function text is not serialized)
		const allIds = [temperature.html, packages.html, cert.html].flatMap((html) =>
			Array.from(html.matchAll(/ id="([^"]*)"/g), (match) => match[1])
		)
		expect(allIds).toContain("s-Temperature")
		expect(allIds).toContain("v-Temperature")
		expect(allIds).toContain("t-Temperature")
		for (const id of allIds) {
			expect(id).toBe(id.replace(/\s+/g, ""))
		}
		expect(normalizeText(packages.html)).toContain("Type")
	})
})
