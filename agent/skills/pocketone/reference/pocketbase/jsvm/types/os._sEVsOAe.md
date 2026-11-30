Source: https://pocketbase.io/jsvm/types/os._sEVsOAe.html

# Type alias _sEVsOAe

```ts
_sEVsOAe: noReadFrom & os.File
```

fileWithoutReadFrom implements all the methods of *File other than ReadFrom. This is used to permit ReadFrom to call io.Copy without leading to a recursive call to ReadFrom.
