import { toFixedFloat } from "@/lib/utils"
import type { AlertUnit } from "@/types"

/** Slider and input range for a threshold: 34-210 °F for Temperature in Fahrenheit, else unit/alert bounds with 1-99 fallbacks */
export function getAlertRange(fahrenheit: boolean, valueMin?: number, valueMax?: number): [number, number] {
	return fahrenheit ? [34, 210] : [valueMin ?? 1, valueMax ?? 99]
}

/** Round to a multiple of step, trimming float noise like 0.30000000000000004 */
export function roundToStep(value: number, step: number): number {
	return Number((Math.round(value / step) * step).toFixed(6))
}

/** Number input step and minimum for a unit, which may be finer than the slider */
export function getInputRange(unit: AlertUnit): { step: number; min: number } {
	const step = unit.inputStep ?? unit.step
	return { step, min: Math.min(unit.min, step) }
}

/** Index of the unit to display a stored value in: the first unit if the value is in its range, else the largest unit that fits it on its input-step grid */
export function getUnitIndex(units: AlertUnit[], value: number): number {
	if (value <= units[0].max) {
		return 0
	}
	for (let i = units.length - 1; i > 0; i--) {
		const { min, step } = getInputRange(units[i])
		const val = value / units[i].factor
		if (val >= min && val <= units[i].max && Math.abs(roundToStep(val, step) - val) < 1e-6) {
			return i
		}
	}
	return 0
}

/** Convert a stored threshold (Celsius for Temperature or base unit for unit-select alerts) to its displayed value */
export function toDisplayValue(storedValue: number, fahrenheit: boolean, factor: number): number {
	if (fahrenheit) {
		return toFixedFloat(storedValue * 1.8 + 32, 2)
	}
	return Number((storedValue / factor).toFixed(6))
}

/** Convert a displayed threshold to its stored value */
export function toStoredValue(value: number, fahrenheit: boolean, factor: number): number {
	if (fahrenheit) {
		return Number(((value - 32) / 1.8).toFixed(6))
	}
	return Number((value * factor).toFixed(6))
}

/** Round and clamp a typed threshold input using only explicit unit or alert bounds */
export function normalizeAlertInput(
	value: number,
	{ unit, isCert, min, max }: { unit?: AlertUnit; isCert?: boolean; min?: number; max?: number }
): number {
	let normalized = value
	if (unit) {
		normalized = roundToStep(normalized, getInputRange(unit).step)
	} else if (isCert) {
		normalized = Math.round(normalized)
	}
	if (max != null) {
		normalized = Math.min(normalized, max)
	}
	if (min != null) {
		normalized = Math.max(normalized, min)
	}
	return normalized
}

/** Convert a displayed threshold to another selectable unit, rounded to its input step and clamped to its range */
export function convertToUnit(value: number, currentFactor: number, nextUnit: AlertUnit): number {
	const { step, min } = getInputRange(nextUnit)
	const converted = roundToStep((value * currentFactor) / nextUnit.factor, step)
	return Math.min(Math.max(converted, min), nextUnit.max)
}
