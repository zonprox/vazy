import * as React from "react"
import { cn } from "cn"
import useEmblaCarousel, {
  type UseEmblaCarouselType,
} from "embla-carousel-react"
import { ChevronLeftIcon, ChevronRightIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { useOptionalI18n } from "@/i18n/context"

type CarouselApi = UseEmblaCarouselType[1]
type UseCarouselParameters = Parameters<typeof useEmblaCarousel>
type CarouselOptions = UseCarouselParameters[0]
type CarouselPlugin = UseCarouselParameters[1]

type CarouselProps = {
  opts?: CarouselOptions | undefined
  plugins?: CarouselPlugin | undefined
  orientation?: "horizontal" | "vertical" | undefined
  setApi?: ((api: CarouselApi) => void) | undefined
}

type CarouselContextProps = {
  carouselRef: ReturnType<typeof useEmblaCarousel>[0]
  api: ReturnType<typeof useEmblaCarousel>[1]
  scrollPrev: () => void
  scrollNext: () => void
  canScrollPrev: boolean
  canScrollNext: boolean
} & CarouselProps

const CarouselContext = React.createContext<CarouselContextProps | null>(null)

function useCarousel() {
  const context = React.useContext(CarouselContext)

  if (!context) {
    throw new Error("useCarousel must be used within a <Carousel />")
  }

  return context
}

function Carousel({
  orientation = "horizontal",
  opts,
  setApi,
  plugins,
  className,
  children,
  "aria-roledescription": ariaRoleDescription,
  ...props
}: React.ComponentProps<"div"> & CarouselProps) {
  const { t } = useOptionalI18n()
  const [carouselRef, api] = useEmblaCarousel(
    {
      ...opts,
      axis: orientation === "horizontal" ? "x" : "y",
    },
    plugins
  )
  const [canScrollPrev, setCanScrollPrev] = React.useState(false)
  const [canScrollNext, setCanScrollNext] = React.useState(false)

  const onSelect = React.useCallback((currentApi: CarouselApi) => {
    if (!currentApi) return
    setCanScrollPrev(currentApi.canScrollPrev())
    setCanScrollNext(currentApi.canScrollNext())
  }, [])

  const scrollPrev = React.useCallback(() => {
    api?.scrollPrev()
  }, [api])

  const scrollNext = React.useCallback(() => {
    api?.scrollNext()
  }, [api])

  const resolvedOrientation =
    orientation || (opts?.axis === "y" ? "vertical" : "horizontal")

  const handleKeyDown = React.useCallback(
    (event: React.KeyboardEvent<HTMLDivElement>) => {
      if (event.defaultPrevented || event.nativeEvent.isComposing) return
      const target = event.target instanceof HTMLElement ? event.target : null
      if (
        target?.closest(
          'input, textarea, select, video, audio, [contenteditable="true"], [contenteditable=""]'
        )
      ) {
        return
      }
      if (resolvedOrientation === "vertical") {
        if (event.key === "ArrowUp") {
          event.preventDefault()
          scrollPrev()
        } else if (event.key === "ArrowDown") {
          event.preventDefault()
          scrollNext()
        }
        return
      }
      if (event.key === "ArrowLeft") {
        event.preventDefault()
        scrollPrev()
      } else if (event.key === "ArrowRight") {
        event.preventDefault()
        scrollNext()
      }
    },
    [resolvedOrientation, scrollPrev, scrollNext]
  )

  React.useEffect(() => {
    if (!api || !setApi) return
    setApi(api)
  }, [api, setApi])

  React.useEffect(() => {
    if (!api) return
    onSelect(api)
    api.on("reInit", onSelect)
    api.on("select", onSelect)

    return () => {
      api.off("reInit", onSelect)
      api.off("select", onSelect)
    }
  }, [api, onSelect])

  const contextValue = React.useMemo(
    () => ({
      carouselRef,
      api,
      opts,
      orientation: resolvedOrientation,
      scrollPrev,
      scrollNext,
      canScrollPrev,
      canScrollNext,
    }),
    [
      carouselRef,
      api,
      opts,
      resolvedOrientation,
      scrollPrev,
      scrollNext,
      canScrollPrev,
      canScrollNext,
    ]
  )

  return (
    <CarouselContext value={contextValue}>
      <div
        onKeyDownCapture={handleKeyDown}
        className={cn("relative", className)}
        role="region"
        aria-roledescription={ariaRoleDescription ?? t.common.carouselRoleDescription}
        data-slot="carousel"
        {...props}
      >
        {children}
      </div>
    </CarouselContext>
  )
}

function CarouselContent({ className, ...props }: React.ComponentProps<"div">) {
  const { carouselRef, orientation } = useCarousel()

  return (
    <div
      ref={carouselRef}
      className="overflow-hidden"
      data-slot="carousel-content"
    >
      <div
        className={cn(
          "flex",
          orientation === "horizontal" ? "-ms-4" : "-mt-4 flex-col",
          className
        )}
        {...props}
      />
    </div>
  )
}

function CarouselItem({
  className,
  "aria-roledescription": ariaRoleDescription,
  ...props
}: React.ComponentProps<"div">) {
  const { orientation } = useCarousel()
  const { t } = useOptionalI18n()

  return (
    <div
      role="group"
      aria-roledescription={ariaRoleDescription ?? t.common.slideRoleDescription}
      data-slot="carousel-item"
      className={cn(
        "min-w-0 shrink-0 grow-0 basis-full",
        orientation === "horizontal" ? "ps-4" : "pt-4",
        className
      )}
      {...props}
    />
  )
}

function CarouselPrevious({
  className,
  type,
  render,
  nativeButton,
  variant = "outline",
  size = "icon-sm",
  label,
  ...props
}: React.ComponentProps<typeof Button> & { label?: string | undefined }) {
  const { orientation, scrollPrev, canScrollPrev } = useCarousel()
  const { t } = useOptionalI18n()
  const resolvedType =
    render || nativeButton === false ? type : (type ?? "button")

  return (
    <Button
      type={resolvedType}
      render={render}
      nativeButton={nativeButton}
      data-slot="carousel-previous"
      variant={variant}
      size={size}
      className={cn(
        "absolute touch-manipulation rounded-full",
        orientation === "horizontal"
          ? "inset-y-0 -start-12 my-auto"
          : "-top-12 start-1/2 -translate-x-1/2 rotate-90 rtl:translate-x-1/2",
        className
      )}
      disabled={!canScrollPrev}
      onClick={scrollPrev}
      {...props}
    >
      <ChevronLeftIcon aria-hidden="true" className="rtl:rotate-180" />
      <span className="sr-only">{label ?? t.common.previous}</span>
    </Button>
  )
}

function CarouselNext({
  className,
  type,
  render,
  nativeButton,
  variant = "outline",
  size = "icon-sm",
  label,
  ...props
}: React.ComponentProps<typeof Button> & { label?: string | undefined }) {
  const { orientation, scrollNext, canScrollNext } = useCarousel()
  const { t } = useOptionalI18n()
  const resolvedType =
    render || nativeButton === false ? type : (type ?? "button")

  return (
    <Button
      type={resolvedType}
      render={render}
      nativeButton={nativeButton}
      data-slot="carousel-next"
      variant={variant}
      size={size}
      className={cn(
        "absolute touch-manipulation rounded-full",
        orientation === "horizontal"
          ? "inset-y-0 -end-12 my-auto"
          : "-bottom-12 start-1/2 -translate-x-1/2 rotate-90 rtl:translate-x-1/2",
        className
      )}
      disabled={!canScrollNext}
      onClick={scrollNext}
      {...props}
    >
      <ChevronRightIcon aria-hidden="true" className="rtl:rotate-180" />
      <span className="sr-only">{label ?? t.common.next}</span>
    </Button>
  )
}

export {
  type CarouselApi,
  Carousel,
  CarouselContent,
  CarouselItem,
  CarouselPrevious,
  CarouselNext,
  useCarousel,
}
