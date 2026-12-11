import { useState } from "react"

interface DateRangeCalendarProps {
  startDate: string
  endDate: string
  onChange: (startDate: string, endDate: string) => void
  onClose: () => void
}

function dateKey(date: Date): string {
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`
}

export function dateLabel(value: string): string {
  if (!value) return "Any date"
  const [year, month, day] = value.split("-").map(Number)
  return new Date(year, month - 1, day).toLocaleDateString(undefined, { dateStyle: "medium" })
}

export function DateRangeCalendar({
  startDate,
  endDate,
  onChange,
  onClose,
}: DateRangeCalendarProps) {
  const initial = startDate || endDate ? (startDate || endDate).split("-").map(Number) : []
  const [month, setMonth] = useState(() =>
    initial.length
      ? new Date(initial[0], initial[1] - 1, 1)
      : new Date(new Date().getFullYear(), new Date().getMonth(), 1),
  )
  const [selecting, setSelecting] = useState<"start" | "end">("start")
  const firstWeekday = new Date(month.getFullYear(), month.getMonth(), 1).getDay()
  const daysInMonth = new Date(month.getFullYear(), month.getMonth() + 1, 0).getDate()
  const cells = Array.from(
    { length: Math.ceil((firstWeekday + daysInMonth) / 7) * 7 },
    (_, index) => {
      const day = index - firstWeekday + 1
      return day >= 1 && day <= daysInMonth ? day : null
    },
  )
  const today = dateKey(new Date())
  const nextMonthDisabled =
    month.getTime() >= new Date(new Date().getFullYear(), new Date().getMonth(), 1).getTime()
  const weekdayLabels = Array.from({ length: 7 }, (_, day) =>
    new Intl.DateTimeFormat(undefined, { weekday: "short" }).format(new Date(2023, 0, day + 1)),
  )

  const selectDate = (day: number) => {
    const picked = dateKey(new Date(month.getFullYear(), month.getMonth(), day))
    if (selecting === "start") {
      onChange(picked, endDate && endDate < picked ? "" : endDate)
      setSelecting("end")
    } else {
      onChange(startDate, picked)
      onClose()
    }
  }

  return (
    <div className="absolute left-0 top-full z-50 mt-2 w-[320px] max-w-[95vw] rounded-xl border border-gray-200 bg-white p-3 text-gray-800 shadow-xl dark:border-white/10 dark:bg-[#202323] dark:text-gray-100">
      <div className="mb-3 flex gap-2 text-xs">
        <button
          type="button"
          onClick={() => setSelecting("start")}
          className={`min-w-0 flex-1 rounded-lg p-2 text-left ${selecting === "start" ? "bg-green-100 text-green-800 dark:bg-green-900/40 dark:text-green-300" : "bg-gray-100 dark:bg-white/5"}`}
        >
          <span className="block text-gray-500 dark:text-gray-400">From</span>
          <span className="block truncate">{dateLabel(startDate)}</span>
        </button>
        <button
          type="button"
          onClick={() => setSelecting("end")}
          className={`min-w-0 flex-1 rounded-lg p-2 text-left ${selecting === "end" ? "bg-green-100 text-green-800 dark:bg-green-900/40 dark:text-green-300" : "bg-gray-100 dark:bg-white/5"}`}
        >
          <span className="block text-gray-500 dark:text-gray-400">Through</span>
          <span className="block truncate">{dateLabel(endDate)}</span>
        </button>
      </div>
      <div className="mb-3 flex items-center justify-between px-1">
        <span className="text-sm font-semibold">
          {new Intl.DateTimeFormat(undefined, { month: "long", year: "numeric" }).format(month)}
        </span>
        <div className="flex gap-1">
          <button
            type="button"
            aria-label="Previous month"
            onClick={() => setMonth(new Date(month.getFullYear(), month.getMonth() - 1, 1))}
            className="rounded-full p-1 hover:bg-gray-100 dark:hover:bg-white/10"
          >
            ‹
          </button>
          <button
            type="button"
            aria-label="Next month"
            disabled={nextMonthDisabled}
            onClick={() => setMonth(new Date(month.getFullYear(), month.getMonth() + 1, 1))}
            className="rounded-full p-1 hover:bg-gray-100 disabled:opacity-30 dark:hover:bg-white/10"
          >
            ›
          </button>
        </div>
      </div>
      <div className="grid grid-cols-7 gap-y-1 border-b border-gray-200 pb-2 text-center text-xs text-gray-500 dark:border-white/10 dark:text-gray-400">
        {weekdayLabels.map((label, index) => (
          <span key={index}>{label}</span>
        ))}
      </div>
      <div className="mt-1 grid grid-cols-7 gap-y-1 text-center text-sm">
        {cells.map((day, index) => {
          if (!day) return <span key={index} />
          const key = dateKey(new Date(month.getFullYear(), month.getMonth(), day))
          const selected = key === startDate || key === endDate
          const inRange = Boolean(startDate && endDate && key > startDate && key < endDate)
          const disabled =
            key > today || (selecting === "end" && Boolean(startDate && key < startDate))
          return (
            <button
              key={index}
              type="button"
              disabled={disabled}
              onClick={() => selectDate(day)}
              aria-label={dateLabel(key)}
              className={`mx-auto flex h-9 w-9 items-center justify-center rounded-full disabled:cursor-not-allowed disabled:opacity-30 ${selected ? "bg-[#18aa5c] text-white" : inRange ? "bg-green-100 dark:bg-green-900/30" : key === today ? "border border-[#18aa5c] text-[#18aa5c]" : "hover:bg-gray-100 dark:hover:bg-white/10"}`}
            >
              {day}
            </button>
          )
        })}
      </div>
      <div className="mt-3 flex justify-between border-t border-gray-200 pt-2 text-sm dark:border-white/10">
        <button
          type="button"
          onClick={() => {
            onChange("", "")
            setSelecting("start")
          }}
          className="text-gray-500 hover:text-gray-800 dark:hover:text-white"
        >
          Clear dates
        </button>
        <button type="button" onClick={onClose} className="font-medium text-[#18aa5c]">
          Done
        </button>
      </div>
    </div>
  )
}
