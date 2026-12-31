import { describe, expect, mock, test } from "bun:test"
import type { AlertUnit } from "@/types"

mock.module("@lingui/core/macro", () => ({
	t: (strings: unknown) => {
		if (typeof strings === "string") return strings
		const value = strings as { 0?: string }
		return value?.[0] ?? ""
	},
}))

const {
	convertToUnit,
	getAlertRange,
	getInputRange,
	getUnitIndex,
	normalizeAlertInput,
	roundToStep,
	toDisplayValue,
	toStoredValue,
} = await import("./alert-thresholds")

// Unit definitions match internal/site/src/lib/alerts.ts:88-89 (Bandwidth), see PRD FR-6 / AC-6.
const mbps: AlertUnit = { unit: " MB/s", factor: 1, min: 1, max: 250, step: 1, inputStep: 0.1 }
const gbps: AlertUnit = { unit: " GB/s", factor: 1000, min: 0.1, max: 5, step: 0.1 }

describe("alert threshold helpers", () => {
	// PRD FR-5, AC-5 / design §3.1: Temperature range is 34-210 °F and defaults to 1-99 °C otherwise
	test("returns the Temperature range for Celsius and Fahrenheit", () => {
		expect(getAlertRange(true)).toEqual([34, 210])
		expect(getAlertRange(false)).toEqual([1, 99])
	})

	// PRD FR-4, AC-4 / design §3.1: Temperature is stored in Celsius and displayed in Fahrenheit
	test("converts Temperature values between Celsius storage and Fahrenheit display", () => {
		expect(toDisplayValue(71, true, 1)).toBe(159.8)
		expect(toStoredValue(159.8, true, 1)).toBe(71)
		expect(toStoredValue(160, true, 1)).toBe(71.111111)
		expect(toDisplayValue(71.111111, true, 1)).toBe(160)
	})

	// PRD FR-6, AC-6 / design §3.1: Bandwidth is stored in the first unit's factor
	test("converts Bandwidth values between stored MB/s and displayed units", () => {
		expect(toDisplayValue(3000, false, 1000)).toBe(3)
		expect(toStoredValue(3, false, 1000)).toBe(3000)
		expect(toDisplayValue(300, false, 1000)).toBe(0.3)
		expect(toStoredValue(0.3, false, 1000)).toBe(300)
	})

	// PRD FR-6, AC-6 / design §3.1: first-unit rule plus input-step grid for larger units
	test("infers the unit using the first-unit rule and input-step grid", () => {
		const units = [mbps, gbps]
		expect(getUnitIndex(units, 200)).toBe(0)
		expect(getUnitIndex(units, 250)).toBe(0)
		expect(getUnitIndex(units, 300)).toBe(1)
		expect(getUnitIndex(units, 3000)).toBe(1)
		expect(getUnitIndex(units, 500)).toBe(1)
		expect(getUnitIndex(units, 550)).toBe(0)
	})

	// PRD FR-6 / design §3.1: step rounding trims float noise
	test("rounds to the input step without float noise", () => {
		expect(roundToStep(0.25, 0.1)).toBe(0.3)
		expect(roundToStep(0.30000000000000004, 0.1)).toBe(0.3)
	})

	// PRD FR-6 / design §3.1: number inputs use the unit's input step and accept values down to it
	test("computes number input range from unit step and input step", () => {
		expect(getInputRange(mbps)).toEqual({ step: 0.1, min: 0.1 })
		expect(getInputRange(gbps)).toEqual({ step: 0.1, min: 0.1 })
	})

	// PRD FR-5, AC-5 / design §3.1: without explicit bounds, typed Temperature input is not clamped
	test("normalizes Temperature input without clamping to the default range", () => {
		for (const input of [1, 16, 160, 300]) {
			expect(normalizeAlertInput(input, { isCert: false })).toBe(input)
		}
	})

	// PRD FR-6, AC-6 / design §3.1: certificate rounds to whole days; Bandwidth rounds and clamps to explicit bounds
	test("normalizes certificate and Bandwidth inputs with explicit bounds", () => {
		expect(normalizeAlertInput(14.4, { isCert: true, min: 1, max: 365 })).toBe(14)
		expect(normalizeAlertInput(0.5, { isCert: true, min: 1, max: 365 })).toBe(1)
		expect(normalizeAlertInput(500, { isCert: true, min: 1, max: 365 })).toBe(365)
		expect(normalizeAlertInput(0.05, { isCert: true, min: 1, max: 365 })).toBe(1)
		expect(normalizeAlertInput(0.05, { unit: mbps, min: 0.1, max: 250 })).toBe(0.1)
		expect(normalizeAlertInput(5.4, { unit: gbps, min: 0.1, max: 5 })).toBe(5)
	})

	// PRD FR-6, AC-6 / design §3.1: switching units converts, rounds, and clamps to the target range
	test("converts values when switching units and clamps to the target range", () => {
		expect(convertToUnit(250, 1, gbps)).toBe(0.3)
		expect(convertToUnit(100, 1, gbps)).toBe(0.1)
		expect(convertToUnit(0.3, 1000, mbps)).toBe(250)
		expect(toStoredValue(0.3, false, 1000)).toBe(300)
	})
})
