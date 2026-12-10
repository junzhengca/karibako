@{
    Severity     = @('Error', 'Warning')
    ExcludeRules = @(
        # The installer and scripts report progress to an interactive console.
        'PSAvoidUsingWriteHost',
        # Script-local helpers are not cmdlets, so -WhatIf support adds nothing.
        'PSUseShouldProcessForStateChangingFunctions',
        # Renaming helpers shared across released scripts would churn the bundle for style alone.
        'PSUseSingularNouns',
        'PSUseApprovedVerbs'
    )
}
