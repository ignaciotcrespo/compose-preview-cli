# Feature Ideas

Based on [Previewing Your KMP-Driven Compose UI Without Losing Your Mind](https://medium.com/@jacksonfdam/previewing-your-kmp-driven-compose-ui-without-losing-your-mind-81a63b71dfd2) and current tool capabilities.

## 1. Custom/Multi-Preview annotation detection (high value)

The scanner only matches `@Preview` literally. Custom multi-preview annotations like `@WcdPreview`, `@ThemePreviews`, `@FontScalePreviews` — which wrap multiple `@Preview`s — are invisible.

We should resolve custom annotations to their underlying `@Preview` declarations so users following the multi-preview pattern get full coverage.

## 2. PreviewParameterProvider awareness (medium value)

Detect which previews use `PreviewParameterProvider<T>` and show the provider's state count. Helps understand how many variants a single preview function generates (e.g., loading, error, success states).

## 3. Group previews by screen/feature (medium value)

Add a "group by feature" view that clusters related previews (e.g., all `LoginScreen*` previews together) instead of a flat list. Follows the `<Feature>Screen` / `<Feature>Content` naming convention from the article.

## 4. Light/Dark mode quick toggle (low-medium value)

Add a keybind to re-launch the current preview forcing dark or light mode via `uiMode` parameter, without needing separate preview functions for each.

## 5. Preview coverage report (low-medium value)

We already count composables per module. Surface a "coverage" metric: how many `@Composable` functions have corresponding `@Preview` functions. The article emphasizes this as a best practice.

## 6. Screenshot comparison / grid view (ambitious)

Show multiple preview variants side by side in the terminal or web viewer. Useful for comparing light/dark, different states, or font scale variants at a glance.
